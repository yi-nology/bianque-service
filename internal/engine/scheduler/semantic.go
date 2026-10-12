// embedding 语义路由层（批次一百一十八 A 项，对标 2026 行业主流的「快层在前、LLM 在后」
// 混合级联）：条目路由描述向量化预计算，输入向量近邻匹配，cosine 过线即路由——同义改写
// 不再依赖手补词表（历史事故的最大来源：负载曲线/捞 pod 日志/k8s集群诊断 全是词面覆盖
// 不足的实弹），且命中时省一次 LLM 分类调用。
//
// 层序：P0 红线守门之后、LLM 语义面之前（classifyTail 尾段头部）。被禁专家（插拔）在
// 命中判定时过滤——语义面构建时不过闸，SwapPlug 无需重建向量面（en() 每次判定即时生效）。
// embedding 端点复用 rag.embedding 配置；未装配/构建失败/单次向量化失败一律静默旁路，
// 确定性链路照常兜底——语义层是加速与覆盖增益件，不是正确性依赖件。
package scheduler

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/agentkit/knowledge/rag"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
)

// DefaultSemanticMinScore cosine 近邻缺省下限。宁缺勿滥：语义层误派的代价（进错专家烧
// 一轮 LLM）高于漏派（落到 LLM 面，多一次分类调用）。阈值校准走 golden 路由集扫参。
const DefaultSemanticMinScore = 0.5

// semanticTimeout 面构建（批量向量化）与单次输入向量化的上限。构建失败=层关闭；
// 输入向量化失败=本轮旁路。挂起不冻结编排（与 llmClassifyTimeout 同纪律）。
const semanticTimeout = 60 * time.Second

// semanticEntry 候选条目：描述向量预计算，命中判定纯内存 cosine（零额外网络调用）。
type semanticEntry struct {
	slug     string
	priority string
	vec      []float32
}

// semanticFace 语义面不可变快照（与 llmFace 同构：整体原子换新，读侧一次 Load 一致视图）。
// queryInstr 查询侧 instruction 前缀（批次二百二十九）：指令感知模型 query 侧带任务
// 指令、条目侧不带——只作用于 semanticRoute 的输入向量化，条目预计算零触碰。
type semanticFace struct {
	embedder   rag.Embedder
	entries    []semanticEntry
	minScore   float64
	queryInstr string
}

// semScore 命中判定的数据载体（排序选优 + 留痕文案）。
type semScore struct {
	slug     string
	priority string
	score    float64
}

// semanticRoute 语义层判定（classifyTail 头部调用）。hit=true 时 dec 为最终决策；
// 未装配/未过线/失败/显式域词让位返回 false 落后续层。各结局全量留痕（layer=semantic），
// 观测计数 hit/miss/error/yield 四态——持续性 error 即 embedding 端点异常的告警面。
func (r *IntentRouter) semanticRoute(ctx context.Context, lower string, en func(string) bool,
	kwSlots Slots, trace *[]TraceNode) (Decision, bool) {
	face := r.semFace.Load()
	if face == nil {
		return Decision{}, false
	}
	lctx, cancel := context.WithTimeout(ctx, semanticTimeout)
	defer cancel()
	qtext := lower
	if face.queryInstr != "" {
		qtext = face.queryInstr + lower // 指令感知模型 query 侧前缀（条目侧不带）
	}
	vecs, err := face.embedder.Embed(lctx, []string{qtext})
	if err != nil || len(vecs) != 1 || len(vecs[0]) == 0 {
		detail := "空向量"
		if err != nil {
			detail = err.Error()
		}
		*trace = append(*trace, TraceNode{Layer: "semantic", Label: "语义面",
			Detail: "输入向量化失败，旁路落 LLM 面（" + detail + "）"})
		metrics.ObserveIntentSemantic("error")
		return Decision{}, false
	}
	input := vecs[0]
	var hits []semScore
	for _, e := range face.entries {
		if s := cosine(input, e.vec); s >= face.minScore {
			hits = append(hits, semScore{slug: e.slug, priority: e.priority, score: s})
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	explicitSlug, explicitKw, _ := longestDomainKeyword(r.table.Entries(), lower, en)
	// 插拔闸门即时生效：最高分候选被禁时顺位取下一个启用条目（与 LLM 面构建期过滤不同——
	// 语义面跨 SwapPlug 存活，闸门只能在判定时点执行）。
	for _, h := range hits {
		if !en(h.slug) {
			plugNote(trace, h.slug)
			continue
		}
		// 显式域词一致性（域词短路/显式域词优先/closeLLMWin 三处同语义的第四处，
		// 2026-10-12 sess-1012-4uv5fmqv 实弹：「Kylin Insights查询：…」被 cosine 0.66
		// 劫去 k8s-health 弹十一集群反问墙）：输入显式点名**其他**条目的 route_keyword
		// 复合短语（rune≥4，须过否定守门；故障链统筹位例外照旧）时，embedding 近邻
		// 不得抢跑显式点名——整个语义面让位落确定性面（LLM 面/显式域词优先层/词表层
		// 按既有次序接管）。点名条目与语义命中同属时保持接管（省一次 LLM 分类，无劫持）。
		if explicitSlug != "" && explicitSlug != h.slug &&
			agents.KeywordHit(lower, explicitKw) && !r.faultChainSupremacy(lower, en, explicitSlug) {
			*trace = append(*trace, TraceNode{Layer: "semantic", Label: "语义面",
				Detail: "显式域词「" + explicitKw + "」在场（" + explicitSlug + "），语义命中 " +
					h.slug + " 让位落确定性面"})
			metrics.ObserveIntentSemantic("yield")
			return Decision{}, false
		}
		*trace = append(*trace, TraceNode{Layer: "semantic", Label: "语义匹配「" + h.slug + "」",
			Hit: true, Winner: true, Target: h.slug,
			Detail: fmt.Sprintf("cosine=%.2f ≥ %.2f，embedding 语义层接管（省一次 LLM 分类）",
				h.score, face.minScore)})
		metrics.ObserveIntentSemantic("hit")
		return Decision{Priority: h.priority, Target: h.slug, WantPlan: kwSlots.PlanTrue(),
			Slots:  kwSlots,
			Reason: fmt.Sprintf("embedding 语义匹配 %.2f → %s", h.score, h.slug),
			Source: "semantic", Trace: *trace}, true
	}
	top := "无候选"
	if len(hits) > 0 {
		top = fmt.Sprintf("最高 %s %.2f", hits[0].slug, hits[0].score)
	}
	*trace = append(*trace, TraceNode{Layer: "semantic", Label: "语义面",
		Detail: fmt.Sprintf("无候选过线（%s < %.2f），落 LLM 面", top, face.minScore)})
	metrics.ObserveIntentSemantic("miss")
	return Decision{}, false
}

// SemanticConfusable 自混淆审计的产出条目：两 RoutingTable 条目向量近邻过阈——查询
// 落到两者任意措辞上都可能摇摆（路由冲突对，需词表消歧、描述改写或合并处理）。
type SemanticConfusable struct {
	A, B  string
	Score float64
}

// SemanticConfusables 全语义面自混淆审计（校准样本薄的补位审计——golden 只测查询侧，
// 本审计测专家条目之间的语义距离）：对语义面全部条目两两 cosine，报告 ≥ minScore 的
// 冲突对（分数降序）。语义面未装配返回 nil。
func (r *IntentRouter) SemanticConfusables(minScore float64) []SemanticConfusable {
	face := r.semFace.Load()
	if face == nil {
		return nil
	}
	var out []SemanticConfusable
	for i := range face.entries {
		for j := i + 1; j < len(face.entries); j++ {
			if s := cosine(face.entries[i].vec, face.entries[j].vec); s >= minScore {
				out = append(out, SemanticConfusable{A: face.entries[i].slug, B: face.entries[j].slug, Score: s})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return out
}

// SetSemanticFace 装配/重建语义面（boot 与 reload-rebuild 经 buildIntentRouter 共用；
// nil embedder=卸载）。queryInstr=查询侧 instruction 前缀（批次二百二十九；指令感知
// 模型 query 侧带任务指令、条目侧不带——只作用于判定时输入向量化）。向量化的候选文本
// = route_desc（缺省按领域+触发词合成，与 LLM 面 buildRoutes 同源）+ 触发词行——给向量
// 同时锚定语义与词面两路信号。构建失败=层关闭并返回错误（调用方告警不阻断启动——语义层
// 缺位只影响覆盖不影响正确性）。
func (r *IntentRouter) SetSemanticFace(embedder rag.Embedder, minScore float64, queryInstr string) error {
	if embedder == nil {
		r.semFace.Store(nil)
		return nil
	}
	if minScore <= 0 || minScore >= 1 {
		minScore = DefaultSemanticMinScore
	}
	var texts []string
	var entries []semanticEntry
	for _, e := range r.table.Entries() {
		desc := e.RouteDesc
		if desc == "" {
			desc = fmt.Sprintf("%s（触发词：%s）", strings.Join(e.Domain, "/"), strings.Join(e.RouteKeywords, "/"))
		}
		if len(e.RouteKeywords) > 0 {
			desc += "\n触发词：" + strings.Join(e.RouteKeywords, "、")
		}
		texts = append(texts, desc)
		entries = append(entries, semanticEntry{slug: e.Slug, priority: e.RoutePriority})
	}
	if len(texts) == 0 {
		r.semFace.Store(nil)
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), semanticTimeout)
	defer cancel()
	vecs, err := embedder.Embed(ctx, texts)
	if err != nil {
		r.semFace.Store(nil)
		return fmt.Errorf("语义路由面向量化失败（层关闭）: %w", err)
	}
	if len(vecs) != len(entries) {
		r.semFace.Store(nil)
		return fmt.Errorf("语义路由面向量化条数不符（%d != %d，层关闭）", len(vecs), len(entries))
	}
	for i := range entries {
		entries[i].vec = vecs[i]
	}
	r.semFace.Store(&semanticFace{embedder: embedder, entries: entries, minScore: minScore, queryInstr: queryInstr})
	return nil
}

// ApplySemanticFace 治理覆盖热应用缝（批次二百；settings 侧经稳定的 *Scheduler 实例
// 调用——reload 换 Deps 不换实例，d() 即当前路由器，换装后重放不会落到旧路由器）。
// nil embedder=卸载语义面（旁路）。
func (s *Scheduler) ApplySemanticFace(embedder rag.Embedder, minScore float64, queryInstr string) error {
	if r := s.d().Intent; r != nil {
		return r.SetSemanticFace(embedder, minScore, queryInstr)
	}
	return nil
}

// cosine 向量夹角余弦（零向量/维度不齐返回 0——维度不齐说明模型输出异常，按不过线处理）。
func cosine(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / math.Sqrt(na*nb)
}
