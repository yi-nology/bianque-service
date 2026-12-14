// run_knowledge.go — 知识检索与公开资料检索装配（自 run.go 拆出）：rag.backend 选型
// （milvus/local 两态）、重扫飞轮接线与 Milvus 全量重索引收敛同文件。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/pagination"

	"github.com/cloudwego/eino/components/tool"
	"github.com/oagentkit/rag"
	"github.com/oagentkit/rag/milvus"
	"github.com/oekit/concurrency/fanout"
	ekitretry "github.com/oekit/concurrency/retry"
	"github.com/oekit/logx"
	"github.com/oekit/pkg/encoding"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/kbgroup"
	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
	"git.enjoye.top/enjoydream/bianque/internal/search"
	"git.enjoye.top/enjoydream/bianque/internal/service/packknowledge"
)

// kbPlane 知识检索装配产物：KB=nil 表示检索面禁用（两后端全败时）；Rescan 恒非 nil
// （禁用时空操作，background 飞轮无条件接线）；IndexFiles nil=local（走 Rescan 全量
// 重建）；注释契约见 background.go rescan 闭包。
type kbPlane struct {
	KB         rag.KnowledgeService
	Milvus     *milvus.Store
	Local      *rag.Local
	Rescan     func()
	IndexFiles func(files []string)
	// Embedder rag.embedding 实例（批次一百九十五 R1：记忆语义检索共用同一 embedding
	// 面——rag.embedding 双主人段第三主；nil=配置不全，记忆检索走包含匹配旁路）。
	Embedder func(ctx context.Context, text string) ([]float32, error)
}

// setupKnowledgeBackend 知识检索后端装配（rag.backend 选择：local=TF-IDF 零依赖 /
// milvus=向量语义检索）。milvus 配置不全或连接失败 → 回退 local 并告警——检索面永不因
// 向量面缺失而禁用（2026-09-28 Milvus 解禁批；此前 pending 关账由用户拍板解禁）。
// sessionTeam 会话→团队闭包（批次二百三十九团队分片；组合根注入，nil=不启用团队过滤）。
// milvusDialWindow Milvus 拨号+建表窗（批三百一十四）：gRPC 对不可达地址在
// WaitForStateChange 无界等待——「连接失败启动自动回退 local」的承诺被打破
// （golden/评测实例起服永超时实证，goroutine 栈定位 GrpcClient.connect）。带时限
// ctx 后可达即连、不可达如期失败走回退；ctx 只覆盖拨号与建表，建好后的检索
// RPC 各带自己的 ctx，不影响长连接生命周期。
const milvusDialWindow = 15 * time.Second

// milvusDialCtx 拨号窗 ctx（测试传短窗验证有界性）。
func milvusDialCtx(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), d)
}

func setupKnowledgeBackend(cfg *conf.Config, log logx.Logger,
	sessionTeam func(ctx context.Context, sessionID string) string) kbPlane {
	var p kbPlane
	embedCfg := cfg.RAG.Embedding
	embedReady := embedCfg.BaseURL != "" && embedCfg.APIKeyEnv != "" && embedCfg.Model != "" && embedCfg.Dim > 0
	if embedReady { // 记忆语义检索共用面（批次一百九十五 R1；双主人段第三主——与意图语义/知识索引同源）
		emb := rag.NewOpenAIEmbedder(embedCfg.BaseURL, os.Getenv(embedCfg.APIKeyEnv), embedCfg.Model, embedCfg.Dim)
		p.Embedder = func(ctx context.Context, text string) ([]float32, error) {
			vecs, err := emb.Embed(ctx, []string{text})
			if err != nil {
				return nil, err
			}
			if len(vecs) == 0 {
				return nil, ekiterrors.New("空向量")
			}
			return vecs[0], nil
		}
	}
	if strings.EqualFold(cfg.RAG.Backend, "milvus") {
		if !embedReady {
			log.Warnf("rag.backend=milvus 但 rag.embedding 配置不全（base_url/api_key_env/model/dim），回退 local TF-IDF")
		} else {
			dialCtx, dialCancel := milvusDialCtx(milvusDialWindow)
			ms, err := milvus.NewStore(dialCtx, milvus.Config{
				Address:    cfg.RAG.Milvus.Address,
				Collection: cfg.RAG.Milvus.Collection,
			}, rag.NewOpenAIEmbedder(embedCfg.BaseURL, os.Getenv(embedCfg.APIKeyEnv), embedCfg.Model, embedCfg.Dim))
			dialCancel()
			if err != nil {
				log.Warnf("Milvus 连接失败（%s），回退 local TF-IDF: %v", cfg.RAG.Milvus.Address, err)
			} else {
				p.Milvus = ms
				// 混合检索（批次一百九十九 R10，agentkit v0.14.0 Hybrid）：向量路+词料路
				// RRF 融合——词料路=同目录 Local TF-IDF（纯内存随 Rescan 重建）；目录不可用
				// 时降级纯向量（检索面永不因一路缺失禁用，双路哲学同源）。
				if l, lerr := rag.NewLocal(cfg.Knowledge.Dir); lerr == nil {
					l.Rescan() // 词料路首扫（重启即建，毫秒级）
					p.Local = l
					// 混合路构造（rag v0.12.0 起 NewHybrid 返回 error：任一检索路为 nil
					// 构造期 fail-fast）——装配失败降级纯向量，与词料路不可用同款语义
					// （检索面永不因一路缺失禁用，双路哲学同源）。
					if h, herr := rag.NewHybrid(ms, l); herr == nil {
						p.KB = h
						log.Infof("知识检索后端: hybrid（milvus 向量 + TF-IDF 词料，RRF 融合）addr=%s collection=%s dim=%d", cfg.RAG.Milvus.Address, cfg.RAG.Milvus.Collection, embedCfg.Dim)
					} else {
						p.KB = ms
						log.Warnf("混合检索构造失败（回退纯向量）addr=%s collection=%s: %v", cfg.RAG.Milvus.Address, cfg.RAG.Milvus.Collection, herr)
					}
				} else {
					p.KB = ms
					log.Infof("知识检索后端: milvus（词料路不可用降级纯向量）addr=%s: %v", cfg.RAG.Milvus.Address, lerr)
				}
			}
		}
	}
	if p.KB == nil {
		if l, err := rag.NewLocal(cfg.Knowledge.Dir); err == nil {
			p.KB = l
			p.Local = l
			log.Infof("知识检索后端: local dir=%s", cfg.Knowledge.Dir)
		} else {
			log.Warnf("知识库初始化失败（检索面禁用）: dir=%s err=%v", cfg.Knowledge.Dir, err)
		}
	}
	// milvus 首轮全量索引：异步不阻塞启动（embedding 逐文件网络调用，量随知识面增长）
	// local 后端的飞轮重扫接线（修 2026-10-01）：此前 Rescan 只在 milvus 分支装配，
	// local 归档后仅靠检索期 10 分钟惰性重扫——新文档最长 10 分钟不可检索，K2 类
	//「归档→立即可检」契约在缺省后端下形同虚设。
	p.Rescan = func() {}
	if p.Local != nil {
		p.Rescan = p.Local.Rescan
	}
	if p.Milvus != nil {
		// 增量台账（批次三百三十五）与截断上限：台账记录「已成功入向量面」的文件
		// 内容 sha256，重启重扫只对新增/变更文件调 embedding——大语料（redhat-docs
		// 2385 篇接入）下无台账的每次重启全量重嵌是 20 分钟级+真金成本，台账是
		// 放宽 max_index_files 的前提。IndexFiles（飞轮/控制台增量）同写台账，
		// 避免归档文件在下次重启重扫里白白再嵌一遍。
		idxState := loadKbIndexState(filepath.Join(cfg.Knowledge.Dir, kbIndexStateName))
		maxFiles := cfg.RAG.Milvus.MaxIndexFiles
		if maxFiles <= 0 {
			maxFiles = milvusIndexMaxFiles
		}
		milvusRescan := func() { rescanMilvusIndex(p.Milvus, cfg.Knowledge.Dir, maxFiles, idxState, log) }
		p.Rescan = milvusRescan
		if p.Local != nil { // 混合模式（批次一百九十九 R10）：词料路随飞轮同步重建
			p.Rescan = func() {
				p.Local.Rescan()
				milvusRescan()
			}
		}
		p.IndexFiles = func(files []string) {
			indexed := 0
			for _, f := range files {
				content, err := os.ReadFile(filepath.Join(cfg.Knowledge.Dir, filepath.FromSlash(f)))
				if err != nil {
					continue
				}
				// 批量写=IndexQuiet+批末一次 Flush（v0.14.3）：per-file Flush ~20s/文件，
				// 逐条归档逐条 flush 把秒级增量拖成分钟级。
				if ierr := p.Milvus.IndexQuiet(context.Background(), f, string(content)); ierr != nil {
					log.Warnf("milvus 增量索引失败: file=%s err=%v", f, ierr)
					continue
				}
				idxState.set(f, kbContentHash(string(content)))
				indexed++
			}
			if ferr := p.Milvus.Flush(context.Background()); ferr != nil {
				log.Warnf("milvus 增量批末 flush 失败: %v", ferr)
			}
			if indexed > 0 {
				if serr := idxState.save(); serr != nil {
					log.Warnf("milvus 增量台账落盘失败（下次重扫按变更重建，幂等）: %v", serr)
				}
			}
			if p.Local != nil {
				p.Local.Rescan() // 词料路增量后重建（全量重扫毫秒级）
			}
		}
		go p.Rescan()
	}
	// 知识组去重包装（批次二百二十七）：包装在最终 KB 外——hybrid/纯向量/local
	// 三形态统一生效。Rescan/IndexFiles 仍持裸 Local/Milvus，包装只影响读出与工具面。
	// 团队作用域包装（批次二百三十九）叠在去重层内：先按会话团队过滤再组内去重，
	// 防止被过滤掉位的团队语料挤占 topK（两层均超采样补偿）。
	// 包作用域包装（批 680）再叠在团队层内：先按用户被禁用的包过滤，再团队、再去重。
	//
	// 标题召回兜底（2026-12-13）叠在最外层：基础结果按真实 topK 收敛后，用标题/
	// 小标题词面补回 1–2 条真实正文（rag.Local 不索引标题行，标题查询命中率实测
	// 仅 ~21%）。最外层补回绕过了作用域包装，故 allow 复用同两条判据（团队目录 +
	// 用户禁包）——口径与 teamScope/packScope 严格同源。
	if p.KB != nil {
		allow := func(ctx context.Context, rel string) bool {
			if meta := mcpclient.RequestMetaFromCtx(ctx); meta != nil {
				if sid, _ := meta[mcpclient.MetaSessionID].(string); sid != "" {
					team := sessionTeam(ctx, sid)
					if slug := kbgroup.TeamSlugOf(rel); slug != "" && slug != team {
						return false
					}
				}
			}
			if sc := agents.AssetScopeFrom(ctx); sc != nil && len(sc.Packs) > 0 {
				if pack := packknowledge.PackOfDoc(rel); pack != "" && sc.Packs[pack] {
					return false
				}
			}
			return true
		}
		p.KB = newTitleRecallKB(
			&groupDedupKB{inner: &packScopeKB{inner: &teamScopeKB{inner: p.KB, teamOf: sessionTeam}}, kbDir: cfg.Knowledge.Dir},
			cfg.Knowledge.Dir,
			allow,
		)
		// 飞轮/增量索引后标题索引失效，下次检索惰性重建（MarkDirty 仅原子置空）。
		if tr, ok := p.KB.(*titleRecallKB); ok {
			prevRescan := p.Rescan
			p.Rescan = func() { prevRescan(); tr.MarkDirty() }
			if p.IndexFiles != nil {
				prevIndex := p.IndexFiles
				p.IndexFiles = func(files []string) { prevIndex(files); tr.MarkDirty() }
			}
		}
	}
	return p
}

// teamScopeKB 团队作用域包装（批次二百三十九，global∪本队 两层语义与记忆
// RecallForTeam 同构）：teams/<slug>/ 语料仅本队会话可见，其余（根目录手册与
// cases/ 全局归档）恒可见。会话身份取自工具执行 ctx 的 RequestMeta（runner 注入，
// 组合根闭包查 session.team——engine 不感知团队，本包装在 main 装配层同规）；
// meta 缺席=控制台检索面（ctx 无会话身份，SearchKnowledge handler 按操作者身份
// 自行过滤），直通不过滤。超采样 topK×4 补偿被过滤掉位的槽位。
type teamScopeKB struct {
	inner  rag.KnowledgeService
	teamOf func(ctx context.Context, sessionID string) string // 组合根注入；nil=未装配直通
}

func (w *teamScopeKB) Retrieve(ctx context.Context, query string, topK int, filter rag.Filter) ([]rag.Chunk, error) {
	topK = pagination.Policy{DefaultPageSize: 5, MaxPageSize: -1}.NormalizeLimit(topK)
	team, scoped := "", false
	if meta := mcpclient.RequestMetaFromCtx(ctx); meta != nil && w.teamOf != nil {
		if sid, _ := meta[mcpclient.MetaSessionID].(string); sid != "" {
			team = w.teamOf(ctx, sid)
			scoped = true
		}
	}
	chunks, err := w.inner.Retrieve(ctx, query, topK*4, filter)
	if err != nil || !scoped {
		return chunks, err
	}
	// 未挂团会话（team==""）：条件退化为仅 global。
	out := make([]rag.Chunk, 0, topK)
	for _, c := range chunks {
		if slug := kbgroup.TeamSlugOf(c.Metadata["file"]); slug == "" || slug == team {
			out = append(out, c)
			if len(out) == topK {
				break
			}
		}
	}
	return out, nil
}

// AsTool 重建工具面（同 groupDedupKB 语义：直透 inner.AsTool 会绕过包装检索语义）。
// rag v0.9.0 起 NewSearchTool 返回 error 通道（rag#31）：schema 是静态结构体，
// 构造失败即编程错误——panic 保留旧版库的等价语义（此前库内 panic），错误文本透出。
func (w *teamScopeKB) AsTool() tool.BaseTool {
	t, err := rag.NewSearchTool(w)
	if err != nil {
		panic(fmt.Sprintf("knowledge: 构建 teamScope 检索工具失败: %v", err))
	}
	return t
}

// packScopeKB 包作用域包装（批 680）：本人可用面关闭的包，其知识语料不得再被召回
// （此前只有全局包停用会删缓存；用户级「我的插件」关包后 search_knowledge 仍能答该包
// 内容）。作用域从轮次 ctx 读（调度器每轮挂载；控制台检索面由 handler 自行收口）。
// 先过滤后截断（超采样补偿），避免被禁用语料挤占 topK。非包语料无归属，不受影响。
type packScopeKB struct {
	inner rag.KnowledgeService
}

func (w *packScopeKB) Retrieve(ctx context.Context, query string, topK int, filter rag.Filter) ([]rag.Chunk, error) {
	topK = pagination.Policy{DefaultPageSize: 5, MaxPageSize: -1}.NormalizeLimit(topK)
	sc := agents.AssetScopeFrom(ctx)
	if sc == nil || len(sc.Packs) == 0 {
		return w.inner.Retrieve(ctx, query, topK, filter)
	}
	chunks, err := w.inner.Retrieve(ctx, query, topK*4, filter)
	if err != nil {
		return chunks, err
	}
	out := make([]rag.Chunk, 0, topK)
	for _, c := range chunks {
		doc := c.Metadata["file"]
		if doc == "" {
			doc = c.Metadata["path"] // 后端可插拔：Local 填 file/path 两形并存
		}
		if pack := packknowledge.PackOfDoc(doc); pack != "" && sc.Packs[pack] {
			continue
		}
		out = append(out, c)
		if len(out) == topK {
			break
		}
	}
	return out, nil
}

// AsTool 重建工具面（同 teamScope/groupDedup 纪律：直透 inner.AsTool 会绕过过滤语义）。
func (w *packScopeKB) AsTool() tool.BaseTool {
	t, err := rag.NewSearchTool(w)
	if err != nil {
		panic(fmt.Sprintf("knowledge: 构建 packScope 检索工具失败: %v", err))
	}
	return t
}

// groupDedupKB 知识组去重包装（批次二百二十七）：归档语料同输入多案例是常态
// （生产实测 4441 份仅 259 组、>94% 索引行是重复副本，docs/RAG_ASSESSMENT_20261008.md），
// topK 被同组重复挤位=有效结果数缩水。检索超采样 topK×3 后按组键（cases 标题行，
// 键语义单源 internal/kbgroup）组内保首个，截回 topK。标题行读不到（非案例格式/
// 静态手册）各自成组不去重——包装是纯增益，检索语义零变化。
type groupDedupKB struct {
	inner rag.KnowledgeService
	kbDir string
}

func (g *groupDedupKB) Retrieve(ctx context.Context, query string, topK int, filter rag.Filter) ([]rag.Chunk, error) {
	topK = pagination.Policy{DefaultPageSize: 5, MaxPageSize: -1}.NormalizeLimit(topK)
	chunks, err := g.inner.Retrieve(ctx, query, topK*3, filter)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(chunks))
	out := make([]rag.Chunk, 0, topK)
	for _, c := range chunks {
		key := c.Metadata["file"]
		if k := kbgroup.KeyFromDoc(filepath.Join(g.kbDir, filepath.FromSlash(key))); k != "" {
			key = k
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, c)
		if len(out) == topK {
			break
		}
	}
	return out, nil
}

// AsTool 重建工具面（rag.NewSearchTool 导出缝）——直透 inner.AsTool 会把工具
// 调用绕过包装检索语义。error 通道同上：静态 schema 失败即编程错误，panic 透出原文。
func (g *groupDedupKB) AsTool() tool.BaseTool {
	t, err := rag.NewSearchTool(g)
	if err != nil {
		panic(fmt.Sprintf("knowledge: 构建 groupDedup 检索工具失败: %v", err))
	}
	return t
}

// registerKnowledgeTool 知识检索工具注册（kb 为 nil 或 AsTool 无产出=不注册）。
func registerKnowledgeTool(kb rag.KnowledgeService, builtinRegistry map[string]tool.BaseTool) {
	if kb == nil {
		return
	}
	kbTool := kb.AsTool()
	if kbTool == nil {
		return
	}
	builtinRegistry["search_knowledge"] = kbTool
}

// setupWebSearch P5 概念类兜底检索（SearXNG 自建实例；base_url 空=关闭，概念类走引导
// 话术降级——不注入工具、不派发节点）。必须在 buildRunner 之前装配。
func setupWebSearch(cfg *conf.Config, log logx.Logger,
	builtinRegistry map[string]tool.BaseTool) search.Service {
	if cfg.WebSearch.BaseURL == "" {
		return nil
	}
	ws := search.NewSearxng(cfg.WebSearch.BaseURL, cfg.WebSearch.Timeout.Std())
	ws.DefaultTopK = cfg.WebSearch.TopK
	wsTool := ws.AsTool()
	builtinRegistry["web_search"] = wsTool
	log.Infof("公开资料检索已启用: %s（top_k=%d）——P5 概念类走 websearch 调研", cfg.WebSearch.BaseURL, cfg.WebSearch.TopK)
	return ws
}

// milvusIndexMaxFiles 向量面收录文件数缺省上限（rag.milvus.max_index_files 覆盖；
// 按修改时间取最近）。批次三百三十五起重扫为增量形态，上限只约束首次建索引成本。
const milvusIndexMaxFiles = 500

// kbIndexStateName 增量索引台账文件名（knowledge 根目录隐藏件；非 .md 不入语料面）。
const kbIndexStateName = ".milvus-index-state.json"

// kbContentHash 台账键值：内容 sha256 hex（size+mtime 不可靠——rsync/tar 恢复会改
// mtime 保内容，备份回滚会改内容保 mtime，内容哈希两头都稳）。
func kbContentHash(content string) string {
	return encoding.Sha256(content)
}

// kbIndexState 增量索引台账：rel → 已成功入向量面的内容 sha256。缺失/损坏=空台账
// （全量重建安全侧，索引幂等）。save 原子替换（tmp+rename）——多实例共享 knowledge
// 目录并发重扫最坏=同批文件重复索引一次（Upsert 幂等），台账文件本身恒完整。
type kbIndexState struct {
	mu      sync.Mutex
	path    string
	entries map[string]string
}

func loadKbIndexState(path string) *kbIndexState {
	st := &kbIndexState{path: path, entries: map[string]string{}}
	data, err := os.ReadFile(path)
	if err != nil {
		return st
	}
	var m map[string]string
	if err := json.Unmarshal(data, &m); err != nil || m == nil {
		return st
	}
	st.entries = m
	return st
}

func (s *kbIndexState) get(rel string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.entries[rel]
}

func (s *kbIndexState) set(rel, sum string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries[rel] = sum
}

func (s *kbIndexState) delete(rel string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.entries, rel)
}

// keys 台账键快照（删除对账用；不共享底层 map，调用方只读遍历）。
func (s *kbIndexState) keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.entries))
	for k := range s.entries {
		out = append(out, k)
	}
	return out
}

func (s *kbIndexState) save() error {
	s.mu.Lock()
	data, err := json.Marshal(s.entries)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// milvusIndexer 增量重扫消费的 Milvus 写面（*milvus.Store 满足；单测假件挂此缝）。
type milvusIndexer interface {
	IndexQuiet(ctx context.Context, file string, content string) error
	DeleteFile(ctx context.Context, file string) error
	Flush(ctx context.Context) error
}

// transientIndexErr 索引写入瞬态错误分类（可重试）：限流/拒连/EOF/超时。TEI 在
// 突发负载下会 panic 自重启（queue.rs「receiver is too behind」，生产历史
// RestartCount=16；批335 首轮建索引实弹——2 秒拒连窗内 1,014 文件即死无重试），
// docker 自动拉起约 2 秒——退避重试即自愈。非瞬态（413 超长/维度不符等）单次
// 即返不拖启动，判据与语义面 setSemanticFaceRetry（批249）同口径。
func transientIndexErr(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "rate limit") ||
		strings.Contains(s, "connection refused") ||
		strings.Contains(s, "connection reset") ||
		strings.Contains(s, "EOF") ||
		strings.Contains(s, "timeout")
}

// rescanMilvusIndex Milvus 后端的知识目录增量重索引（批次三百三十五：sha256 台账
// 对账，替代每轮全量重嵌）：遍历 knowledge 目录全部 .md（含 cases/ 与语料子目录），
// 台账命中（内容未变）跳过=零 embedding 调用；新增/变更文件逐文件 IndexQuiet
// （幂等：文件内先删后写）；台账在而磁盘已删的文件定点清向量行（文件删除后
// 旧行仍参与检索挤占 topK，必须清）。文件名语义与 Local 对齐（相对 knowledge 根
// 的路径，检索结果 Metadata["file"] 同形）。embedding 是逐文件网络调用——首次建
// 索引量随语料面线性增长，调用方自行决定同步/异步（装配层 go 协程不阻塞启动）。
func rescanMilvusIndex(ms milvusIndexer, dir string, maxFiles int, st *kbIndexState, log logx.Logger) {
	if ms == nil || dir == "" {
		return
	}
	type candidate struct {
		rel string
		mod time.Time
	}
	var cands []candidate
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".md") {
			return nil //nolint:nilerr // 单文件不可读跳过继续（与 Local.Rescan 同语义）
		}
		rel, rerr := filepath.Rel(dir, path)
		if rerr != nil {
			return nil //nolint:nilerr
		}
		if info, ierr := d.Info(); ierr == nil {
			cands = append(cands, candidate{rel: filepath.ToSlash(rel), mod: info.ModTime()})
		} else {
			cands = append(cands, candidate{rel: filepath.ToSlash(rel)})
		}
		return nil //nolint:nilerr
	})
	if err != nil {
		log.Warnf("milvus 重索引遍历失败: dir=%s err=%v", dir, err)
		return
	}
	// 删除对账用全盘集合（截断前的全部在盘文件）：台账有而磁盘无=已删，清向量行。
	totalFiles := len(cands)
	onDisk := make(map[string]bool, len(cands))
	for _, c := range cands {
		onDisk[c.rel] = true
	}
	deleted := 0
	for _, rel := range st.keys() {
		if onDisk[rel] {
			continue
		}
		if derr := ms.DeleteFile(context.Background(), rel); derr != nil {
			log.Warnf("milvus 已删文件清理失败（台账保留，下轮重试）: file=%s err=%v", rel, derr)
			continue
		}
		st.delete(rel)
		deleted++
	}
	// 上限保护：embedding 首次建索引是逐文件网络调用，语料面无限增长会把首轮拖成
	// 小时级——超限按修改时间取最近 N 个，更旧的不入向量面（Local TF-IDF 仍全量
	// 覆盖，两面互补）。被截断文件的既有台账/向量行原样保留（内容未变仍可检索）。
	if maxFiles > 0 && len(cands) > maxFiles {
		sort.Slice(cands, func(i, j int) bool { return cands[i].mod.After(cands[j].mod) })
		log.Warnf("milvus 索引面截断: 共 %d 个文档，按修改时间取最近 %d 个（其余由 Local TF-IDF 覆盖；放宽走 rag.milvus.max_index_files）",
			len(cands), maxFiles)
		cands = cands[:maxFiles]
	}
	// 并发 2：摊总时长又不触 Upsert/Delete 限流（v0.14.3 起 Flush 移出逐文件路径
	// =批末统一一次）；单文件失败退避重试 3 次（限流/embedding 抖动瞬时拒绝，retry
	// 即成功）。台账只收成功件——失败文件下轮重扫按新增重建（幂等）。
	var mu sync.Mutex
	n, skipped, fail := 0, 0, 0
	lastSave := 0
	// 扇出骨架走 oekit/concurrency/fanout（家族库深采第五波）：固定 2 worker、
	// 逐项失败不扩散、panic 收编进项错误并经钩子留痕——裸 goroutine + 信号量 +
	// WaitGroup 的手写形态就此退场。
	_, _ = fanout.Map(context.Background(), cands, 2, func(_ context.Context, c candidate) (struct{}, error) {
		content, rerr := os.ReadFile(filepath.Join(dir, filepath.FromSlash(c.rel)))
		if rerr != nil {
			mu.Lock()
			fail++
			mu.Unlock()
			return struct{}{}, nil
		}
		sum := kbContentHash(string(content))
		if st.get(c.rel) == sum {
			mu.Lock()
			skipped++
			mu.Unlock()
			return struct{}{}, nil
		}
		// 退避骨架走 oekit/concurrency/retry（本仓其余重试同一原语）：手写
		// time.Sleep 算式曾与注释漂移——同批的语义面装配那段写「2s/4s」实跑
		// 4s/8s。指数退避按 Delay×2^(attempt-1) 给出 1s/2s，与注释一致。
		ierr := ekitretry.Do(context.Background(), ekitretry.Config{
			Attempts:    3,
			Delay:       1 * time.Second,
			Exponential: true,
			Retryable:   transientIndexErr,
		}, func(attempt int) error {
			return ms.IndexQuiet(context.Background(), c.rel, string(content))
		})
		if ierr != nil {
			log.Warnf("milvus 重索引失败: file=%s err=%v", c.rel, ierr)
			mu.Lock()
			fail++
			mu.Unlock()
			return struct{}{}, nil
		}
		st.set(c.rel, sum)
		mu.Lock()
		n++
		// 周期性台账落盘（每 100 件）：大语料首轮建索引是 30 分钟级窗口，中途
		// 进程被杀（发版/主机颠簸重启）只丢最近一段进度而非全部重嵌。
		if n-lastSave >= 100 {
			lastSave = n
			mu.Unlock()
			if serr := st.save(); serr != nil {
				log.Warnf("milvus 增量台账周期落盘失败（收尾再试）: %v", serr)
			}
		} else {
			mu.Unlock()
		}
		return struct{}{}, nil
	}, fanout.WithOnItemError(func(i int, err error) {
		log.Warnf("milvus 重索引子任务 panic（已收编，不影响其余文件）: file=%s err=%v", cands[i].rel, err)
	}))
	if n > 0 || deleted > 0 {
		if ferr := ms.Flush(context.Background()); ferr != nil {
			log.Warnf("milvus 重索引批末 flush 失败（growing segments 已可检索，持久化待补）: %v", ferr)
		}
	}
	if serr := st.save(); serr != nil {
		log.Warnf("milvus 增量台账落盘失败（下次重扫按变更重建，幂等）: %v", serr)
	}
	log.Infof("milvus 增量重索引完成: dir=%s total=%d indexed=%d skipped=%d failed=%d deleted=%d",
		dir, totalFiles, n, skipped, fail, deleted)
}
