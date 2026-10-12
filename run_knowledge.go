// run_knowledge.go — 知识检索与公开资料检索装配（自 run.go 拆出）：rag.backend 选型
// （milvus/local 两态）、重扫飞轮接线与 Milvus 全量重索引收敛同文件。
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"git.enjoye.top/enjoydream/agentkit/knowledge/rag"
	"git.enjoye.top/enjoydream/ekit/observability/logx"
	"github.com/cloudwego/eino/components/tool"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/kbgroup"
	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
	"git.enjoye.top/enjoydream/bianque/internal/search"
)

// kbPlane 知识检索装配产物：KB=nil 表示检索面禁用（两后端全败时）；Rescan 恒非 nil
// （禁用时空操作，background 飞轮无条件接线）；IndexFiles nil=local（走 Rescan 全量
// 重建）；注释契约见 background.go rescan 闭包。
type kbPlane struct {
	KB         rag.KnowledgeService
	Milvus     *rag.MilvusStore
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
				return nil, fmt.Errorf("空向量")
			}
			return vecs[0], nil
		}
	}
	if strings.EqualFold(cfg.RAG.Backend, "milvus") {
		if !embedReady {
			log.Warnf("rag.backend=milvus 但 rag.embedding 配置不全（base_url/api_key_env/model/dim），回退 local TF-IDF")
		} else {
			dialCtx, dialCancel := milvusDialCtx(milvusDialWindow)
			ms, err := rag.NewMilvusStore(dialCtx, rag.MilvusConfig{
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
					p.KB = rag.NewHybrid(ms, l)
					log.Infof("知识检索后端: hybrid（milvus 向量 + TF-IDF 词料，RRF 融合）addr=%s collection=%s dim=%d", cfg.RAG.Milvus.Address, cfg.RAG.Milvus.Collection, embedCfg.Dim)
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
		milvusRescan := func() { rescanMilvusIndex(p.Milvus, cfg.Knowledge.Dir, log) }
		p.Rescan = milvusRescan
		if p.Local != nil { // 混合模式（批次一百九十九 R10）：词料路随飞轮同步重建
			p.Rescan = func() {
				p.Local.Rescan()
				milvusRescan()
			}
		}
		p.IndexFiles = func(files []string) {
			for _, f := range files {
				content, err := os.ReadFile(filepath.Join(cfg.Knowledge.Dir, filepath.FromSlash(f)))
				if err != nil {
					continue
				}
				// 批量写=IndexQuiet+批末一次 Flush（v0.14.3）：per-file Flush ~20s/文件，
				// 逐条归档逐条 flush 把秒级增量拖成分钟级。
				if ierr := p.Milvus.IndexQuiet(context.Background(), f, string(content)); ierr != nil {
					log.Warnf("milvus 增量索引失败: file=%s err=%v", f, ierr)
				}
			}
			if ferr := p.Milvus.Flush(context.Background()); ferr != nil {
				log.Warnf("milvus 增量批末 flush 失败: %v", ferr)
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
	if p.KB != nil {
		p.KB = &groupDedupKB{inner: &teamScopeKB{inner: p.KB, teamOf: sessionTeam}, kbDir: cfg.Knowledge.Dir}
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
	if topK <= 0 {
		topK = 5
	}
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
func (w *teamScopeKB) AsTool() tool.BaseTool { return rag.NewSearchTool(w) }

// groupDedupKB 知识组去重包装（批次二百二十七）：归档语料同输入多案例是常态
// （215 实测 4441 份仅 259 组、>94% 索引行是重复副本，docs/RAG_ASSESSMENT_20261008.md），
// topK 被同组重复挤位=有效结果数缩水。检索超采样 topK×3 后按组键（cases 标题行，
// 键语义单源 internal/kbgroup）组内保首个，截回 topK。标题行读不到（非案例格式/
// 静态手册）各自成组不去重——包装是纯增益，检索语义零变化。
type groupDedupKB struct {
	inner rag.KnowledgeService
	kbDir string
}

func (g *groupDedupKB) Retrieve(ctx context.Context, query string, topK int, filter rag.Filter) ([]rag.Chunk, error) {
	if topK <= 0 {
		topK = 5
	}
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

// AsTool 重建工具面（rag.NewSearchTool，agentkit v0.14.1 导出缝）——直透
// inner.AsTool 会把工具调用绕过包装检索语义。
func (g *groupDedupKB) AsTool() tool.BaseTool { return rag.NewSearchTool(g) }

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

// milvusIndexMaxFiles 单轮重索引文件上限（按修改时间取最近）。
const milvusIndexMaxFiles = 500

// rescanMilvusIndex Milvus 后端的知识目录全量重索引（对标 Local.Rescan 语义）：
// 遍历 knowledge 目录全部 .md（含 cases/），逐文件 Index（幂等：文件内先删后写）。
// 文件名语义与 Local 对齐（相对 knowledge 根的路径，检索结果 Metadata["file"] 同形）。
// embedding 是逐文件网络调用——文件多时耗时线性增长，调用方自行决定同步/异步。
func rescanMilvusIndex(ms *rag.MilvusStore, dir string, log logx.Logger) {
	if ms == nil || dir == "" {
		return
	}
	// 上限保护（pending「案例量>500 再启」同阈值语义）：embedding 是逐文件网络调用，
	// 知识面无限增长会把全量重索引拖成小时级+真金成本——超限按修改时间取最近 N 个，
	// 更旧的不入向量面（Local TF-IDF 仍全量覆盖，两面互补）。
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
		log.Warnf("milvus 全量重索引遍历失败: dir=%s err=%v", dir, err)
		return
	}
	if len(cands) > milvusIndexMaxFiles {
		sort.Slice(cands, func(i, j int) bool { return cands[i].mod.After(cands[j].mod) })
		log.Warnf("milvus 索引面截断: 共 %d 个文档，按修改时间取最近 %d 个（其余由 Local TF-IDF 覆盖）",
			len(cands), milvusIndexMaxFiles)
		cands = cands[:milvusIndexMaxFiles]
	}
	// 并发 2：摊总时长又不触 Upsert/Delete 限流（v0.14.3 起 Flush 移出逐文件路径
	// =批末统一一次，per-file Flush ~20s/文件是全量重索引主导成本，实测 22min/135
	// 文件→预期分钟级）；单文件失败退避重试 3 次（限流/embedding 抖动瞬时拒绝，retry 即成功）。
	var mu sync.Mutex
	n, fail := 0, 0
	sem := make(chan struct{}, 2)
	var wg sync.WaitGroup
	for _, c := range cands {
		wg.Add(1)
		go func(c struct {
			rel string
			mod time.Time
		}) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			content, rerr := os.ReadFile(filepath.Join(dir, filepath.FromSlash(c.rel)))
			if rerr != nil {
				mu.Lock()
				fail++
				mu.Unlock()
				return
			}
			var ierr error
			for attempt := 0; attempt < 3; attempt++ {
				if attempt > 0 {
					time.Sleep(time.Duration(500*(1<<attempt)) * time.Millisecond) // 1s/2s 退避
				}
				ierr = ms.IndexQuiet(context.Background(), c.rel, string(content))
				if ierr == nil {
					break
				}
				if !strings.Contains(ierr.Error(), "rate limit") {
					break // 非限流错误不重试
				}
			}
			if ierr != nil {
				log.Warnf("milvus 重索引失败: file=%s err=%v", c.rel, ierr)
				mu.Lock()
				fail++
				mu.Unlock()
				return
			}
			mu.Lock()
			n++
			mu.Unlock()
		}(c)
	}
	wg.Wait()
	if ferr := ms.Flush(context.Background()); ferr != nil {
		log.Warnf("milvus 全量重索引批末 flush 失败（growing segments 已可检索，持久化待补）: %v", ferr)
	}
	log.Infof("milvus 全量重索引完成: dir=%s ok=%d fail=%d", dir, n, fail)
}
