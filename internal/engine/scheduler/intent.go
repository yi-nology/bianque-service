// Package scheduler 调度器：意图路由（混合双面之智能面）+ 环节编排（确定性代码，PHASE1_PLAN §4.2）。
// 路由算法实现《路由表设计规范》决策链：① 治理硬规则 → ② 消歧（二阶）→ ③ P0 红线守门（确定性，
// 先于 LLM）→ LLM 语义选路 → ④ 优先级 P1→P6（一阶关键词）→ ⑤ P6 症状兜底 → 降级自答。
// 路由数据全部来自 agents.RoutingTable（领域包 experts/ 外置，含治理硬规则 _shared/hard_rules.yaml），
// 新增专家只改注册表，本文件无需变更。
// 全链路留痕：每层 tried/hit/miss 记入 Decision.Trace，随 intent_routed 事件落台账，
// 控制台渲染为决策树——路由出错从「看结果反推」变成「看分支」。
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	clarifykit "git.enjoye.top/enjoydream/agentkit/clarify"
	agentkitrouter "git.enjoye.top/enjoydream/agentkit/router"
	"git.enjoye.top/enjoydream/agentkit/textutil"
	"github.com/cloudwego/eino/components/model"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
)

// minLLMConfidence LLM 分类置信度门槛（由 agentkit Classify 自守：未达门槛返回错误）。
const minLLMConfidence = 0.6

// 路由目标（Phase① 拓扑内存在的节点；其余目标由路由表驱动、调度器通用直派）。
const (
	TargetPatrol = "workflow/system-patrol"
	// TargetHealthcheck A6 健康检查入口（entry=healthcheck 专用目标）：不是注册 agent，
	// 是 healthcheckFlow 的分派哨兵值——确定性检查器管道，不经路由与 LLM。
	TargetHealthcheck       = "__healthcheck__"
	TargetSecurity          = "specialists/security-assistant"
	TargetFault             = agents.HardRuleTarget
	TargetLogAnalysis       = "workflow/log-analysis"
	TargetRootCause         = "workflow/rootcause-analysis"
	TargetAskOps            = agents.AskOpsSlug
	TargetScriptAssistant   = "platform/script-assistant"
	TargetTerminalAssistant = "platform/terminal-assistant"
	TargetKnowledgeBase     = "platform/knowledge-base"
	TargetWebSearch         = "platform/websearch" // P5 概念类兜底（websearch 配置了才派发；调度器内部直达）
	TargetSelf              = "self"               // 调度自答（P5 概念类）——未接检索时给引导话术
)

// TraceNode 决策树节点（intent_routed 事件 payload.trace[] 的元素）：本条输入依次经过的
// 判定分支。miss 分支（hit=false）与被抢跑分支（hit=true 且 winner=false）都留痕——
// 前者看「为什么没走」，后者看「语义面与词表面的分歧」（实弹复盘：负载曲线被 LLM 判进
// 巡检时，词表层本会命中 ask-ops 的「负载」）。Target 记录该分支指向的目标（有的话），
// 供观测面统计 LLM/词表分歧与前端下钻。
type TraceNode struct {
	Layer  string `json:"layer"`            // hard|disambig|p0|llm|keyword|fallback|self|dispatch|clarify|plug
	Label  string `json:"label"`            // 节点说明（规则词/路由名/层名）
	Hit    bool   `json:"hit"`              // 该分支是否命中
	Winner bool   `json:"winner,omitempty"` // 最终路由落点（恰有一个）
	Target string `json:"target,omitempty"` // 分支指向（agent slug；self/concept 类节点留空）
	Detail string `json:"detail,omitempty"` // 置信度/命中词/优先级/未命中说明
}

// ClarifyOption 澄清选项（intent_routed payload.options[] 元素）：消歧反问的可枚举答案。
// Label 直接可作为用户回答（含分支上下文词，确定性衔接可匹配）；Target 为命中后的落点
// （供前端展示去向）。前端渲染快捷应答按钮，用户免手打。
type ClarifyOption struct {
	Label  string `json:"label"`
	Target string `json:"target,omitempty"`
}

// Decision 意图决策（对齐 agentkit router.Decision 形态，全量落 bq_event）。
type Decision struct {
	Priority   string          `json:"priority"`           // P0-P6
	Target     string          `json:"target"`             // agent slug 或 self
	WantPlan   bool            `json:"want_plan"`          // 方案意图槽位投影（见 Slots；保留字段兼容既有消费者）
	Action     string          `json:"action,omitempty"`   // 空=路由；clarify=消歧失败，需向用户澄清（action 槽位投影）
	Question   string          `json:"question,omitempty"` // clarify 时的澄清话术
	Clarify    string          `json:"clarify,omitempty"`  // clarify 时的消歧关键词（挂起到会话，供下一轮确定性衔接）
	Options    []ClarifyOption `json:"options,omitempty"`  // clarify 时的可枚举选项（快捷应答）
	Reason     string          `json:"reason"`
	Source     string          `json:"source"`               // keyword|keyword-hard|disambig|fallback|llm|clarify|pinned
	Slots      Slots           `json:"slots,omitempty"`      // 意图槽位（plan/action，含来源与证据；空 = 无槽位填充）
	Arbitrated bool            `json:"arbitrated,omitempty"` // LLM/词表分歧后高优先级词表仲裁胜出（观测计数用）
	Trace      []TraceNode     `json:"trace,omitempty"`
}

// keywordRule 硬规则（治理铁律）：处置/执行意图不咨询 LLM/消歧/关键词表——必须确定性命中。
// 数据已外置 experts/_shared/hard_rules.yaml（agents.HardRule），本类型仅是调度器侧视图。
type keywordRule = agents.HardRule

// routerSlotSpecs LLM 语义面槽位定义（与选路同一分类调用顺带提取，零额外调用；
// 确定性词表始终优先——关键词命中不可被 LLM 槽位值推翻）。
var routerSlotSpecs = []agentkitrouter.SlotSpec{
	{Name: SlotPlan, Description: "用户是否要求产出方案/处置/修复/执行变更动作（true/false）；纯咨询、查询现状、解释概念为 false"},
	{Name: SlotTarget, Description: "用户输入指向的诊断目标类型：host=远程主机（含主机名/IP）| k8s=K8s 集群或 Pod | local=本机 | none=未提及目标；不确定时省略本槽"},
}

// routerSlots 分类调用的实际槽位集：plan 槽恒在；standard_symptom 槽仅当词表声明了
// 维度（零词表=不进 prompt，分类行为与存量逐字节一致）。
func routerSlots(tbl *agents.RoutingTable) []agentkitrouter.SlotSpec {
	specs := make([]agentkitrouter.SlotSpec, len(routerSlotSpecs))
	copy(specs, routerSlotSpecs)
	if dims := tbl.TermDimensions(); len(dims) > 0 {
		specs = append(specs, agentkitrouter.SlotSpec{Name: SlotStandard,
			Description: "用户输入症状对应的标准运维维度键（只能从此清单选一，无匹配则省略本槽）：" + strings.Join(dims, "/")})
	}
	return specs
}

// llmTarget LLM 路由名 → 表条目映射（同源生成，Classify 时回查）。
type llmTarget struct {
	slug     string
	priority string
}

// llmFace LLM 语义面的不可变快照（router + 路由名映射整体原子换新）。
// SwapPlug 热替换与运行中会话的 Classify 并发——router/byPath 曾是两个裸字段无锁写读，
// 是真实 data race；整体装进快照经 atomic.Pointer 发布，读侧一次 Load 拿到一致视图。
type llmFace struct {
	router *agentkitrouter.Router
	byPath map[string]llmTarget
}

// IntentRouter 意图路由：硬规则 → 消歧（确定性）→ P0 守门 → LLM 选路（agentkit router，
// 路由描述同源生成）→ 优先级关键词 → P6 症状兜底。mock/无 LLM 时直接走确定性路径（测试可重放）。
// plug 插拔视图（平台化）：nil=全启用；各层命中判定前先过闸，被禁条目 miss 留痕 layer=plug。
type IntentRouter struct {
	face       atomic.Pointer[llmFace] // LLM 语义面快照（nil=确定性模式）
	table      *agents.RoutingTable
	chatModel  model.BaseChatModel // SwapPlug 重建 LLM 候选面用
	plug       atomic.Pointer[agents.Plugboard]
	chainProbe atomic.Value // func(string) bool 链视图成员探针（nil=退回 custom 前缀正则）
}

// SetChainProbe 注入链视图成员判定（生产=Scheduler.IsChainInView，装配期接线）。
// 出域层的「绑定对象是链」判定与 classifyFor 直派分支必须同语义——探针化是为了
// 包声明链（非 custom 前缀）在两层拿到同一答案（2026-10-01 包链直派 bug 修复件）。
func (r *IntentRouter) SetChainProbe(fn func(string) bool) { r.chainProbe.Store(fn) }

// isChainSlug 绑定对象是否为链：探针优先；未接线（测试/降级装配）退回 custom 前缀。
func (r *IntentRouter) isChainSlug(slug string) bool {
	if p, ok := r.chainProbe.Load().(func(string) bool); ok && p != nil {
		return p(slug) || agents.ValidCustomChainSlug(slug)
	}
	return agents.ValidCustomChainSlug(slug)
}

// SetChatModel 热更换意图 LLM（settings 页模型换装跟随，spec 2026-09-20-console-settings-page）：
// nil=回落确定性关键词模式。按当前插拔视图重建 LLM 候选面，失败回滚保留旧面（与
// SwapPlug 同一回滚语义）。plug 未注入时按全启用建面（与构造期一致）。
func (r *IntentRouter) SetChatModel(m model.BaseChatModel) error {
	old := r.chatModel
	r.chatModel = m
	if m == nil {
		r.face.Store(nil)
		return nil
	}
	var enabledFn func(string) bool
	if p := r.plug.Load(); p != nil {
		enabledFn = r.enabled()
	}
	routes, byPath := buildRoutes(r.table, enabledFn)
	rr, err := agentkitrouter.New(&agentkitrouter.Config{
		Model: m, ModelName: "intent",
		Routes: routes, MinConfidence: minLLMConfidence, Slots: routerSlots(r.table),
	})
	if err != nil {
		r.chatModel = old
		return fmt.Errorf("意图 LLM 面重建失败（保留旧面）: %w", err)
	}
	r.face.Store(&llmFace{router: rr, byPath: byPath})
	return nil
}

// SetPlug 注入插拔视图（nil=全启用）；并按新视图重建 LLM 候选面（被禁专家的
// route_desc 不再进 LLM 面——否则 LLM 会选中被禁专家再被闸门打回，决策树出怪分支）。
// 重建失败保留旧候选面并返回错误（spec §4）。别名 SwapPlug 同义。
func (r *IntentRouter) SetPlug(p *agents.Plugboard) error { return r.SwapPlug(p) }

func (r *IntentRouter) SwapPlug(p *agents.Plugboard) error {
	old := r.plug.Load()
	r.plug.Store(p)
	if r.chatModel == nil {
		return nil // 确定性模式无 LLM 候选面
	}
	routes, byPath := buildRoutes(r.table, r.enabled())
	rr, err := agentkitrouter.New(&agentkitrouter.Config{
		Model: r.chatModel, ModelName: "intent",
		Routes: routes, MinConfidence: minLLMConfidence, Slots: routerSlots(r.table),
	})
	if err != nil {
		r.plug.Store(old) // 回滚：旧候选面继续服务
		return fmt.Errorf("LLM 候选面重建失败（保留旧面）: %w", err)
	}
	r.face.Store(&llmFace{router: rr, byPath: byPath})
	return nil
}

// enabled 当前插拔视图的命中判定函数。
func (r *IntentRouter) enabled() func(string) bool {
	return func(slug string) bool { return r.plug.Load().Enabled(slug) }
}

// NewIntentRouter 构造；chatModel 为 nil 时确定性路径直判。
// 路由表由 registry 启动校验过（目标已注册、调度可达、stub 不直路由等）。
// 插拔视图默认全启用（未调 SetPlug 的装配路径零成本兼容）。
func NewIntentRouter(chatModel model.BaseChatModel, tbl *agents.RoutingTable) (*IntentRouter, error) {
	if tbl == nil {
		return nil, errors.New("intent: 缺少路由表（registry 未加载 agents.yaml）")
	}
	ir := &IntentRouter{table: tbl, chatModel: chatModel}
	routes, byPath := buildRoutes(tbl, nil)
	// concept：P5 概念自答（无 agent），不属于路由表条目。
	routes = append(routes, agentkitrouter.Route{
		Name:        "concept",
		Description: "纯概念问答（如'什么是 LVM'），不产出脚本/命令，也不涉及具体主机",
		Handle: func(ctx context.Context, input string) (string, error) {
			return "", fmt.Errorf("intent: 路由 %q 的 Handle 不应被调用（只取 Decision）", "concept")
		},
	})
	if chatModel == nil {
		return ir, nil
	}
	r, err := agentkitrouter.New(&agentkitrouter.Config{
		Model:         chatModel,
		ModelName:     "intent",
		Routes:        routes,
		MinConfidence: minLLMConfidence, // 门槛由 Classify 自守（低置信/未知名返回错误）
		Slots:         routerSlots(tbl),
	})
	if err != nil {
		return nil, err
	}
	ir.face.Store(&llmFace{router: r, byPath: byPath})
	return ir, nil
}

// buildRoutes LLM 路由面同源生成：条目有路由词或描述即生成一条 Route（名称=slug 尾段，
// 唯一性已在表校验保证）。enabled 非 nil 时被禁条目不生成候选——LLM 看不见被禁专家。
// Handle 统一给占位实现（agentkit router.New 强制每条 Route 带 Handle；本编排器只取
// Classify 的 Decision，Handle 永不触发）——构造与 SwapPlug 重建两条路径共用，缺了
// 占位真实模式下启动即失败（实弹 2026-09-10：SwapPlug 直喂无 Handle 路由被拒）。
func buildRoutes(tbl *agents.RoutingTable, enabled func(string) bool) ([]agentkitrouter.Route, map[string]llmTarget) {
	var routes []agentkitrouter.Route
	byPath := map[string]llmTarget{}
	for _, e := range tbl.Entries() {
		if len(e.RouteKeywords) == 0 && e.RouteDesc == "" {
			continue
		}
		if enabled != nil && !enabled(e.Slug) {
			continue
		}
		desc := e.RouteDesc
		if desc == "" {
			desc = fmt.Sprintf("%s（触发词：%s）", strings.Join(e.Domain, "/"), strings.Join(e.RouteKeywords, "/"))
		}
		name := agents.RouteTail(e.Slug)
		byPath[name] = llmTarget{slug: e.Slug, priority: e.RoutePriority}
		routes = append(routes, agentkitrouter.Route{
			Name: name, Description: desc,
			Handle: func(ctx context.Context, input string) (string, error) {
				return "", fmt.Errorf("intent: 路由 %q 的 Handle 不应被调用（只取 Decision）", name)
			},
		})
	}
	return routes, byPath
}

// llmClassifyTimeout 单次意图分类的 LLM 调用上限（会话取消随之生效；挂起的分类不冻结编排）。
const llmClassifyTimeout = 60 * time.Second

// SlotProbe 语义槽位探测（意图补全，2026-09-24）：硬规则/P0/消歧/词表层胜出的路径不经
// LLM 语义面，target_kind 等语义槽位缺席——目标确认层（target.go）在「将落笼统反问」时
// 调用本探针补一次槽位语义：只取槽位、忽略路由结论与置信门槛（低置信路由 ≠ 槽位不可用）。
// 无 chat model（确定性部署/未装配）返回 false；探针失败静默——反问退化为通用菜单。
// 只在「反问轮」调用：反问轮本就是廉价终态轮，多一次分类调用换来问对问题。
func (r *IntentRouter) SlotProbe(ctx context.Context, input string) (Slots, bool) {
	face := r.face.Load()
	if face == nil || face.router == nil {
		return nil, false
	}
	lctx, cancel := context.WithTimeout(ctx, llmClassifyTimeout)
	defer cancel()
	dec, err := face.router.Classify(lctx, input)
	if err != nil {
		return nil, false
	}
	slots := Slots{}
	if raw, has := dec.Slots[SlotTarget]; has {
		if s, ok := llmTargetKindSlot(raw); ok {
			slots[SlotTarget] = s
		}
	}
	if raw, has := dec.Slots[SlotPlan]; has {
		if s, ok := llmPlanSlot(raw); ok {
			slots[SlotPlan] = s
		}
	}
	if raw, has := dec.Slots[SlotStandard]; has {
		if s, ok := llmStandardSlot(raw, r.stdDims()); ok {
			slots[SlotStandard] = s
		}
	}
	return slots, len(slots) > 0
}

// firstWantPlanHit 全表扫 want_plan_keywords（P1→P6），返回首个命中的方案词及属主条目。
// 方案/处置意图词与路由词同句共现时（「nginx 挂了，帮我重启一下」「磁盘满了，给个修复方案」），
// 路由目标照常、方案意图不丢——WantPlan 是跨层意图槽位（故障链/包链据此衔接方案+审批环节），
// 不该被先命中的路由词吞掉（实弹 2026-09-12 复盘：want_plan 全表扫被 route 词抢跑，意图静默丢失）。
func (r *IntentRouter) firstWantPlanHit(lower string) (kw string, e *agents.RouteEntry, ok bool) {
	for _, entry := range r.table.Entries() {
		for _, w := range entry.WantPlanKeywords {
			if agents.KeywordHit(lower, w) {
				return w, entry, true
			}
		}
	}
	return "", nil, false
}

// plugNote 插拔闸门留痕（被禁条目在该层跳过命中判定；各层 helper 共用）。
func plugNote(trace *[]TraceNode, slug string) {
	*trace = append(*trace, TraceNode{Layer: "plug", Label: "插拔闸门",
		Detail: slug + " 已停用，本层跳过命中判定"})
}

// Classify 意图分类（决策链全留痕）：治理硬规则 → ① 消歧 → P0 红线守门 → LLM →
// ② 优先级 P1→P6 → ③ P6 兜底 → 降级自答。每层 tried/hit 记入 Trace。
// ctx 来自会话编排协程：取消/超时随之传播（此前用 context.Background()，LLM 挂起即会话挂起）。
// history 为可选的跨轮对话历史（多轮续跑）：只进 LLM 语义选路——确定性词表层必须只匹配
// 本轮原始输入，历史里的「执行」「检查」等词会把追问误判成处置/巡检意图。
func (r *IntentRouter) Classify(ctx context.Context, input string, history ...string) Decision {
	lower := strings.ToLower(input)
	dec := r.classifyAll(ctx, input, lower, "", history...)
	return r.attachStandard(dec, lower)
}

// ClassifyPinned 粘性会话的分类入口（专家粘性会话，spec 2026-09-13-expert-pinned-session §2）：
// 硬规则 → P0 红线（安全面不因粘性绕过）→ 粘性判定（出域词表检查）→ 出域/降级时接
// 消歧 + 选路尾段。与全量链的差异仅两处：P0 先于消歧（守门更早更严，仅粘性路径）、
// 域内输入直派绑定专家（跳过消歧/LLM/关键词/症状选路面，本轮零选路调用）。
// pinned 空 = 全量链（防呆兜底）。clarify 挂起的确定性衔接在编排侧先于本入口，优先级更高。
func (r *IntentRouter) ClassifyPinned(ctx context.Context, input, pinned string, history ...string) Decision {
	if strings.TrimSpace(pinned) == "" {
		return r.Classify(ctx, input, history...)
	}
	lower := strings.ToLower(input)
	dec := r.classifyAll(ctx, input, lower, pinned, history...)
	return r.attachStandard(dec, lower)
}

// classifyAll 全量链与粘性链的合并主体（唯一差异 = 粘性分支的层序：P0 先于消歧）。
// 归一槽位不在此落——由 attachStandard 在唯一出海口统一装配（词表治本）。
func (r *IntentRouter) classifyAll(ctx context.Context, input, lower, pinned string, history ...string) Decision {
	var trace []TraceNode
	en := r.enabled() // 插拔视图（nil=全启用）
	wpKw, kwSlots := r.wantPlanScan(lower)
	if d, ok := r.classifyHard(lower, en, &trace); ok {
		d.Trace = trace
		return d
	}
	if pinned != "" {
		if d, ok := r.classifyP0Layer(lower, en, kwSlots, &trace); ok {
			d.Trace = trace
			return d
		}
		if d, ok := r.classifyPinnedLayer(lower, pinned, en, kwSlots, &trace); ok {
			d.Trace = trace
			return d
		}
	}
	// 域词短路（2026-09-21 k8s 106 审计 P0）：输入完整命中某启用条目的 route_keyword
	// 复合短语（rune≥4，防泛词）时消歧让位——泛动词「检查」不再劫持显式领域词
	//（实弹：「k8s集群诊断:检查节点健康」被「检查」劫去 system-patrol，容器自检冒充集群）。
	// 短路仅跳过消歧层：P0 守门与词表层照常（该短语本会被词表层命中）。
	// 显式域词命中 → 消歧让位（泛动词「检查」不得劫持领域词）
	if _, _, explicit := longestDomainKeyword(r.table.Entries(), lower, en); !explicit {
		if d, ok := r.classifyDisambigMerged(lower, en, wpKw, kwSlots, &trace); ok {
			return d
		}
	} else {
		trace = append(trace, TraceNode{Layer: "disambig", Label: "域词短路",
			Detail: "输入显式命中领域关键词（route_keyword），消歧让位"})
	}
	if pinned == "" {
		if d, ok := r.classifyP0Layer(lower, en, kwSlots, &trace); ok {
			d.Trace = trace
			return d
		}
		// 概念题守卫（2026-09-24，P0 之后、LLM/词表之前）：纯概念发问确定性自答——
		// 任何包的 route_keywords 混入裸泛词时（实弹：亲和补挂产出的裸词 Kubernetes 把
		// 「什么是 Kubernetes」在 P6 劫持成专家咨询；HasExplicitRouteWord 会被劫持词
		// 自己骗过，故此处不做路由词让位），概念题被词表层抢跑。构式锚定首尾+短主体+
		// 诊断尾巴排除，命中顺带省一次 LLM 调用。粘性会话不拦——用户点名专家答概念
		// 是其本职。
		if conceptQuestion(lower) {
			trace = append(trace, TraceNode{Layer: "self", Label: "概念题守卫", Hit: true, Winner: true,
				Detail: "纯概念发问（什么是/是什么构式）确定性自答，不经词表层防裸泛词劫持"})
			return r.attachStandard(Decision{Target: TargetSelf, Priority: "P5", Source: "keyword",
				Reason: "概念类问题（确定性识别），不派发专家", Trace: trace}, lower)
		}
	}
	return r.classifyTail(ctx, input, lower, en, kwSlots, &trace, history...)
}

// attachStandard 归一槽位统一落槽（两个分类入口的唯一出海口）：词表命中覆盖一切
// （治本，LLM 同名槽位不可推翻）；词表静默时保留 classifyTail 校验过的 LLM 槽。
func (r *IntentRouter) attachStandard(dec Decision, lower string) Decision {
	if hit, ok := normalizeTerms(r.table, lower); ok {
		dec.Slots = withSlot(dec.Slots, SlotStandard, hit)
		metrics.ObserveTermNormalized("rule")
		return dec
	}
	if s, ok := dec.Slots[SlotStandard]; ok && s.Source == "llm" {
		metrics.ObserveTermNormalized("llm")
	}
	return dec
}

// stdDims 词表维度全集（LLM 槽位值合法性校验用）。
func (r *IntentRouter) stdDims() map[string]bool {
	dims := r.table.TermDimensions()
	m := make(map[string]bool, len(dims))
	for _, d := range dims {
		m[d] = true
	}
	return m
}

// classifyPinnedLayer 粘性直派判定：绑定专家被禁 → 降级全量链（不报错——停用/reload
// 窗口的韧性路径）；输入命中其他专家（非 P0——红线已在先；非绑定专家自身）的
// route_keywords → 粘性失效出域（want_plan 词/symptoms 泛词不作出域判据——前者跨域
// 共现，后者太宽，会把「检查」类追问全部打出域）；否则直派。
// Priority 用 P1 占位：粘性直派不参与优先级比较，仅决策树展示用。
func (r *IntentRouter) classifyPinnedLayer(lower, pinned string, en func(string) bool,
	kwSlots Slots, trace *[]TraceNode) (Decision, bool) {
	// 链会话追问出域（2026-09-28 拍板方案 B）：绑定对象是自定义链时，概念题逃逸粘性
	// 直派落全量链（概念题守卫自答），不再重跑整链烧 LLM。显式路由词出域由下方既有
	// 循环覆盖（链不入路由表，任何条目命中即出域）——classifyFor 的链分支放行后靠
	// 本层放行，两处判定必须同语义（此前只改 classifyFor 被本层抓回，e2e CH-9 实锤）。
	if r.isChainSlug(pinned) && conceptQuestion(lower) {
		*trace = append(*trace, TraceNode{Layer: "pinned", Label: "链出域（概念题）",
			Detail: "绑定诊断链的纯概念发问不重跑整链，接全量路由自答"})
		return Decision{}, false
	}
	if !en(pinned) {
		*trace = append(*trace, TraceNode{Layer: "pinned", Label: "粘性直派（" + pinned + "）",
			Detail: "绑定专家已停用，降级全量路由"})
		return Decision{}, false
	}
	for _, e := range r.table.Entries() {
		if e.Slug == pinned || e.RoutePriority == "P0" || !en(e.Slug) {
			continue
		}
		for _, kw := range e.RouteKeywords {
			if agents.KeywordHit(lower, kw) {
				*trace = append(*trace, TraceNode{Layer: "pinned", Label: "粘性出域「" + kw + "」→ " + e.Slug,
					Hit: true, Target: e.Slug,
					Detail: "命中 " + e.Slug + " 的路由词（" + e.RoutePriority + "），粘性失效接全量链"})
				return Decision{}, false
			}
		}
	}
	*trace = append(*trace, TraceNode{Layer: "pinned", Label: "粘性直派 → " + pinned,
		Hit: true, Winner: true, Target: pinned,
		Detail: "会话绑定专家，跳过消歧/LLM/关键词/症状选路面"})
	return Decision{Priority: "P1", Target: pinned, WantPlan: kwSlots.PlanTrue(), Slots: kwSlots,
		Reason: "会话绑定专家粘性直派（零选路调用）", Source: "pinned"}, true
}

// wantPlanScan 方案槽位·关键词面（want_plan 词表一次全表扫描）：词表命中是治本兜底，
// 各层胜出时随决策携带、不可被 LLM 槽位值推翻；路由目标由所在层决定，槽位与目标正交。
func (r *IntentRouter) wantPlanScan(lower string) (string, Slots) {
	if wpKw, _, wpHit := r.firstWantPlanHit(lower); wpHit {
		return wpKw, Slots{SlotPlan: keywordPlanSlot(wpKw)}
	}
	return "", nil
}

// classifyHard 硬规则层（决策链第 0 层）：处置/执行意图确定性命中（不咨询 LLM；否定守门：
// 「不要执行」不命中；非处置构式守门：处置词落在「怎么执行」「可执行文件」构式内部该处作废——
// 问句/名词性短语是询问/指称不是处置命令，同句真处置词不受牵连）。
// 词面外置 _shared/hard_rules.yaml；kill 类拉丁词走词边界判定（防 skill/killed 误命中）。
// ok=true 时 dec 为最终决策（Trace 由调用方装配，classifyTail 除外）。
func (r *IntentRouter) classifyHard(lower string, en func(string) bool, trace *[]TraceNode) (Decision, bool) {
	note := func(layer, label string, detail string) {
		*trace = append(*trace, TraceNode{Layer: layer, Label: label, Detail: detail})
	}
	for _, rule := range r.table.EffectiveHardRules() {
		maskedOnly := false
		hitCheck := func(kw string, boundary bool) bool {
			if !agents.KeywordHit(lower, kw) {
				return false // 词根本不在句中
			}
			maskedOnly = true // 词在句中，但可能全部落在排除构式内
			if boundary {
				return agents.KeywordHitBoundaryExcept(lower, kw, rule.Excludes)
			}
			return agents.KeywordHitExcept(lower, kw, rule.Excludes)
		}
		// 普通词与词边界词两轮扫描同构（仅 boundary 判定差异），收敛为一个闭包：
		// 词在句中且目标可用即返回命中词；目标被停用转 plugNote 留痕不命中。
		scan := func(kws []string, boundary bool) string {
			for _, kw := range kws {
				if !hitCheck(kw, boundary) {
					continue
				}
				if !en(rule.Target) {
					plugNote(trace, rule.Target)
					continue
				}
				return kw
			}
			return ""
		}
		hitOnce := scan(rule.Keywords, false)
		if hitOnce == "" {
			hitOnce = scan(rule.BoundaryKeywords, true)
		}
		if hitOnce != "" {
			*trace = append(*trace, TraceNode{Layer: "hard", Label: "硬规则「" + hitOnce + "」",
				Hit: true, Winner: true, Target: rule.Target, Detail: "处置/执行意图确定性命中（不咨询 LLM）"})
			return Decision{Priority: rule.Priority, Target: rule.Target, WantPlan: true,
				Slots:  Slots{SlotPlan: {Value: "true", Source: "keyword-hard", Evidence: hitOnce}},
				Reason: "硬规则命中「" + hitOnce + "」", Source: "keyword-hard"}, true
		}
		if maskedOnly {
			if excluded, ex := ruleExcluded(lower, rule); excluded {
				note("hard", "硬规则排除构式「"+ex+"」", "处置词仅出现在问句/名词性构式内，不触发执行链")
			}
		}
	}
	note("hard", "硬规则（执行/kill）", "无处置/执行意图词")
	return Decision{}, false
}

// classifyDisambigMerged 消歧匹配层（二阶，优先级最高）+ 同句方案意图合并。ok=true 时
// dec.Trace 已装配。
// longestDomainKeyword 输入显式命中的最长 route_keyword 复合短语所属条目
// （rune≥4，防单/双字泛词；lower 已归一）。多域同现时最长者胜（k8s集群诊断 > 检查健康）。
// 返回 ok=true 表示存在显式域词命中——消歧让位、仲裁不翻案（显式点名优先）。
func longestDomainKeyword(entries []*agents.RouteEntry, lower string, en func(string) bool) (string, string, bool) {
	bestKw, bestSlug := "", ""
	for _, e := range entries {
		if en != nil && !en(e.Slug) {
			continue
		}
		for _, kw := range e.RouteKeywords {
			if utf8.RuneCountInString(kw) < 4 || !strings.Contains(lower, strings.ToLower(kw)) {
				continue
			}
			if len([]rune(kw)) > len([]rune(bestKw)) {
				bestKw, bestSlug = kw, e.Slug
			}
		}
	}
	if bestKw == "" {
		return "", "", false
	}
	return bestSlug, bestKw, true
}

func (r *IntentRouter) classifyDisambigMerged(lower string, en func(string) bool,
	wpKw string, kwSlots Slots, trace *[]TraceNode) (Decision, bool) {
	if d, ok := r.classifyDisambig(lower, trace, en); ok {
		if wpKw != "" && d.Target != TargetSelf {
			d.Slots = Slots{SlotPlan: keywordPlanSlot(wpKw)}
			d.WantPlan = true
			d.Reason += "；同句方案意图「" + wpKw + "」"
		}
		d.Trace = *trace
		return d, true
	}
	*trace = append(*trace, TraceNode{Layer: "disambig", Label: "消歧规则（审计/报错/检查/切换）",
		Detail: "无消歧关键词命中"})
	return Decision{}, false
}

// classifyP0Layer P0 红线守门层：安全域确定性命中，先于 LLM——LLM 把安全诉求判给低优先级
// 专家或概念自答时红线失守，红线域不赌语义面。仅 P0 提前；P1-P6 仍居 LLM 之后
// （LLM 面优先于词表层的既定拍板不变）。
func (r *IntentRouter) classifyP0Layer(lower string, en func(string) bool,
	kwSlots Slots, trace *[]TraceNode) (Decision, bool) {
	for _, e := range r.table.Entries() {
		if e.RoutePriority != "P0" {
			continue
		}
		if !en(e.Slug) {
			plugNote(trace, e.Slug)
			continue
		}
		for _, kw := range e.RouteKeywords {
			if agents.KeywordHit(lower, kw) {
				*trace = append(*trace, TraceNode{Layer: "p0", Label: "P0 红线词「" + kw + "」",
					Hit: true, Winner: true, Target: e.Slug,
					Detail: "安全域确定性守门（先于 LLM）→ " + e.Slug + planSuffix(kwSlots)})
				return Decision{Priority: e.RoutePriority, Target: e.Slug, WantPlan: kwSlots.PlanTrue(),
					Slots: kwSlots, Reason: "P0 红线词命中「" + kw + "」（确定性守门）", Source: "keyword"}, true
			}
		}
	}
	*trace = append(*trace, TraceNode{Layer: "p0", Label: "P0 红线词", Detail: "未命中，交 LLM 语义面"})
	return Decision{}, false
}

// classifyTail 选路尾段：LLM 语义面 → 优先级 P1→P6 关键词 → P6 兜底 → 降级自答。
// 全量链与粘性出域两条路径共用；history 只进 LLM 面（词表层必须只匹配本轮输入，
// 历史里的「执行」「检查」等词会把追问误判成处置/巡检意图）。
func (r *IntentRouter) classifyTail(ctx context.Context, input, lower string,
	en func(string) bool, kwSlots Slots, trace *[]TraceNode, history ...string) Decision {
	note := func(layer, label string, detail string) {
		*trace = append(*trace, TraceNode{Layer: layer, Label: label, Detail: detail})
	}
	winT := func(layer, label, target, detail string) {
		*trace = append(*trace, TraceNode{Layer: layer, Label: label, Hit: true, Winner: true,
			Target: target, Detail: detail})
	}

	// LLM 语义选路：agentkit Classify 自守门槛——低置信/未知名（含 none）/解析失败均返回
	// 错误，此处 err != nil 一律落确定性兜底路径。多轮时把对话历史带进选路上下文。
	if face := r.face.Load(); face != nil && face.router != nil {
		llmInput := input
		if len(history) > 0 && strings.TrimSpace(history[0]) != "" {
			llmInput = strings.TrimSpace(history[0]) + "\n\n【本轮用户输入】\n" + input
		}
		lctx, cancel := context.WithTimeout(ctx, llmClassifyTimeout)
		dec, err := face.router.Classify(lctx, llmInput)
		cancel()
		if err == nil {
			if t, ok := face.byPath[dec.Route]; ok {
				// 方案槽位·LLM 面（同调用顺带提取）：关键词命中优先，词表静默时采纳 LLM 值。
				llmSlots := kwSlots
				if raw, has := dec.Slots[SlotPlan]; has {
					if s, ok2 := llmPlanSlot(raw); ok2 {
						if _, filled := llmSlots[SlotPlan]; !filled {
							if llmSlots == nil {
								llmSlots = Slots{}
							}
							llmSlots[SlotPlan] = s
						}
					}
				}
				// 标准化槽位·LLM 面：值校验（维度须在词表全集、细分拉丁键）后随槽位走；
				// 词表命中时 attachStandard 覆盖（词表治本）。仲裁翻案分支不带 LLM 槽
				//（与 plan 槽同语义：词表胜出时丢弃 LLM 面）。
				if raw, has := dec.Slots[SlotStandard]; has {
					if s, ok2 := llmStandardSlot(raw, r.stdDims()); ok2 {
						if _, filled := llmSlots[SlotStandard]; !filled {
							llmSlots = withSlot(llmSlots, SlotStandard, s)
						}
					}
				}
				// 目标类型槽位·LLM 面（意图驱动创建，target.go 消费）：枚举校验后随槽位走，
				// 无词表覆盖方（词面信号在 target.go 独立于槽位生效且优先）。
				if raw, has := dec.Slots[SlotTarget]; has {
					if s, ok2 := llmTargetKindSlot(raw); ok2 {
						llmSlots = withSlot(llmSlots, SlotTarget, s)
					}
				}
				// 分歧仲裁收尾：LLM 胜出但词表也命中了**更高优先级**的目标时，词表胜——
				// 高优先级词（P1/P2 复合词、方案词）是更强的显式意图信号，LLM 偏向语义相近
				// 的描述型专家（实弹：负载曲线被 LLM 判进巡检兜底）。同级冲突仍信 LLM
				//（既定拍板：LLM 面优先于同级词表层），分歧全量留痕供复盘。
				if d, arbitrated := r.closeLLMWin(lower, en, trace, dec.Route, t.slug, t.priority,
					dec.Confidence, dec.Reason, llmSlots, kwSlots); arbitrated {
					return d
				}
				return Decision{Priority: t.priority, Target: t.slug, WantPlan: llmSlots.PlanTrue(),
					Slots:  llmSlots,
					Reason: fmt.Sprintf("llm 分类 conf=%.2f %s", dec.Confidence, dec.Reason), Source: "llm", Trace: *trace}
			}
			if dec.Route == "concept" {
				// 概念类同走仲裁：显式方案词/处置词在场时 P5 自答不合适（「给个修复方案」
				// 被 LLM 判成概念类 → 词表 P1/P2 仲裁翻案进故障链）。
				if d, arbitrated := r.closeLLMWin(lower, en, trace, "concept", TargetSelf, "P5",
					dec.Confidence, "概念类", nil, kwSlots); arbitrated {
					return d
				}
				return Decision{Priority: "P5", Target: TargetSelf,
					Reason: fmt.Sprintf("llm 概念类 conf=%.2f", dec.Confidence), Source: "llm", Trace: *trace}
			}
			note("llm", "LLM → "+dec.Route, "路由名未映射，落确定性词表层")
		} else {
			detail := "分类未过门槛/不可用，落确定性词表层"
			// 超时/失败可区分（实弹审计）：LLM 挂满 60s 降级与一次普通低置信在决策树上
			// 曾逐字节相同——超时是最需复盘的分支。
			if errors.Is(err, context.DeadlineExceeded) {
				detail = fmt.Sprintf("LLM 分类超时（%s），落确定性词表层", llmClassifyTimeout)
			} else if err != nil {
				detail = "LLM 分类失败：" + textutil.TruncEllipsis(err.Error(), 120)
			}
			note("llm", "LLM 语义面", detail)
		}
	} else {
		note("llm", "LLM 语义面", "未配置（确定性模式）")
	}

	// ③ 优先级路由 P1→P6（P0 已守门）：与既有语义一致，先全表扫 route_keywords
	// 再全表扫 want_plan_keywords（词序不变，避免行为漂移；want_plan 命中即带方案意图）。
	// route 词命中时同步补带 want_plan 槽位（见 firstWantPlanHit）。
	for _, e := range r.table.Entries() {
		if e.RoutePriority == "P0" {
			continue
		}
		if !en(e.Slug) {
			plugNote(trace, e.Slug)
			continue
		}
		for _, kw := range e.RouteKeywords {
			if agents.KeywordHit(lower, kw) {
				winT("keyword", "「"+kw+"」→ "+e.Slug, e.Slug, "优先级 "+e.RoutePriority+planSuffix(kwSlots))
				return Decision{Priority: e.RoutePriority, Target: e.Slug, WantPlan: kwSlots.PlanTrue(),
					Slots:  kwSlots,
					Reason: "关键词命中「" + kw + "」（" + e.RoutePriority + "）", Source: "keyword", Trace: *trace}
			}
		}
	}
	for _, e := range r.table.Entries() {
		if e.RoutePriority == "P0" {
			continue
		}
		if !en(e.Slug) {
			plugNote(trace, e.Slug)
			continue
		}
		for _, kw := range e.WantPlanKeywords {
			if agents.KeywordHit(lower, kw) {
				winT("keyword", "方案词「"+kw+"」→ "+e.Slug, e.Slug, "优先级 "+e.RoutePriority+" 带方案意图")
				return Decision{Priority: e.RoutePriority, Target: e.Slug, WantPlan: true,
					Reason: "方案/处置意图命中「" + kw + "」（" + e.RoutePriority + "）", Source: "keyword", Trace: *trace}
			}
		}
	}
	note("keyword", "P1-P6 关键词", "未命中")

	// ④ P6 症状兜底：route_keywords 未中时按 symptoms 兜底（symptoms 允许泛词，
	// 全表按 P0→P6 顺序扫描；组名只进留痕文案）。
	for _, e := range r.table.Entries() {
		if e.RoutePriority != "P6" {
			continue
		}
		if !en(e.Slug) {
			plugNote(trace, e.Slug)
			continue
		}
		for _, s := range e.Symptoms {
			if agents.KeywordHit(lower, s) {
				winT("fallback", "症状「"+s+"」→ "+e.Slug, e.Slug, "组:"+e.RouteGroup+planSuffix(kwSlots))
				return Decision{Priority: "P6", Target: e.Slug, WantPlan: kwSlots.PlanTrue(),
					Slots:  kwSlots,
					Reason: "P6 兜底命中症状「" + s + "」（组:" + e.RouteGroup + "）", Source: "fallback", Trace: *trace}
			}
		}
	}
	note("fallback", "P6 症状兜底", "未命中")

	// ⑤ 降级自答。
	winT("self", "降级自答（P5 概念类）", TargetSelf, "无任何规则命中，按概念类引导")
	return Decision{Priority: "P5", Target: TargetSelf, Reason: "无匹配规则，按概念类自答", Source: "keyword", Trace: *trace}
}

// closeLLMWin LLM 胜出后的统一收尾：记录 LLM 节点、收集被抢跑词表命中留痕，并做
// 「严格更高优先级词表翻案」仲裁。arbitrated=false 时 LLM 节点为唯一 winner（d 零值，
// 调用方按原样返回 LLM 决策）；true 时 LLM 节点翻为被抢跑（winner=false），词表胜出
// 节点恰一个 winner，d 为仲裁决策——保证决策树 winner 恰一个的渲染契约。
func (r *IntentRouter) closeLLMWin(lower string, en func(string) bool, trace *[]TraceNode,
	route, slug, prio string, conf float64, reason string, llmSlots, kwSlots Slots) (Decision, bool) {
	sups := r.suppressedKeywordHits(lower, en)
	// 域词短路一致性（P0 配套）：LLM 命中的条目被输入显式点名（route_keyword 包含）
	// 时，其他域词不得仲裁翻案——显式点名优先于优先级（k8s 集群诊断 不被「检查健康」P1 压制）。
	if hitSlug, _, explicitHit := longestDomainKeyword(r.table.Entries(), lower, en); explicitHit && hitSlug == slug {
		sups = nil
	}
	best := arbitrate(sups, prio)
	llmDetail := fmt.Sprintf("conf=%.2f %s%s", conf, reason, planSuffix(llmSlots))
	llmTarget := slug
	if route == "concept" {
		llmTarget = TargetSelf
	}
	if best == nil {
		*trace = append(*trace, TraceNode{Layer: "llm", Label: "LLM → " + route, Hit: true, Winner: true,
			Target: llmTarget, Detail: llmDetail})
		for _, s := range sups {
			*trace = append(*trace, TraceNode{Layer: "keyword", Label: "「" + s.kw + "」→ " + s.slug,
				Hit: true, Target: s.slug, Detail: "被 LLM 抢跑（" + s.prio + "）"})
		}
		return Decision{}, false
	}
	*trace = append(*trace, TraceNode{Layer: "llm", Label: "LLM → " + route, Hit: true, Target: llmTarget,
		Detail: llmDetail + "；被词表仲裁推翻"})
	for _, s := range sups {
		if s.slug == best.slug && s.kw == best.kw {
			continue // 仲裁胜出者单独记 winner 节点，不重复记抢跑
		}
		*trace = append(*trace, TraceNode{Layer: "keyword", Label: "「" + s.kw + "」→ " + s.slug,
			Hit: true, Target: s.slug, Detail: "被 LLM 抢跑（" + s.prio + "）"})
	}
	*trace = append(*trace, TraceNode{Layer: "keyword", Label: "「" + best.kw + "」→ " + best.slug,
		Hit: true, Winner: true, Target: best.slug,
		Detail: "词表仲裁 " + best.prio + " 胜过 LLM " + prio})
	return Decision{Priority: best.prio, Target: best.slug, WantPlan: kwSlots.PlanTrue(),
		Slots:      kwSlots,
		Arbitrated: true,
		Reason: fmt.Sprintf("词表仲裁：「%s」命中 %s（%s），优先级高于 LLM 分类（conf=%.2f）",
			best.kw, best.slug, best.prio, conf),
		Source: "keyword", Trace: *trace}, true
}

// 概念题构式（conceptQuestion 用）：锚定首尾——问句主体之外不得有诉求尾巴
// （「什么是负载高？帮我排查」不构成概念题）。
var (
	conceptQPrefixRe = regexp.MustCompile(`^(什么是|何为|介绍一下|讲讲|简述)[\p{Han}A-Za-z0-9._ -]{1,24}[?？!！。]?$`)
	conceptQSuffixRe = regexp.MustCompile(`^[\p{Han}A-Za-z0-9._ -]{2,16}(是什么意思|是什么)[?？]?$`)
)

// conceptQTailExclude 问句主体含这些词=诊断/追问/方案诉求，不是概念题
// （「CPU 飙高的原因是什么」「介绍下排查步骤」）。逐一 contains，量小不值得词表化。
var conceptQTailExclude = []string{"原因", "问题", "情况", "流程", "步骤", "区别", "影响", "风险",
	"如何", "怎么", "为什么", "哪些", "哪个", "方法", "方案", "建议", "排查", "诊断", "修复", "执行"}

// conceptQuestion 纯概念发问判定（概念题守卫，classifyAll 非粘性路径 P0 后调用）。
// 构式 + 主体排除词双闸，误拦代价是概念题落自答而非专家，宁可放过不可错杀。
func conceptQuestion(lower string) bool {
	if !conceptQPrefixRe.MatchString(lower) && !conceptQSuffixRe.MatchString(lower) {
		return false
	}
	for _, w := range conceptQTailExclude {
		if strings.Contains(lower, w) {
			return false
		}
	}
	return true
}

// HasExplicitRouteWord 输入命中任一已启用条目的 route_keywords（P0 红线词在更早层已接管，
// 不参与此判定）。供标准化反问做显式指令守卫：用户点名了某工作流/域（如「巡检」）时，
// 模糊词只是产出对象（「输出负载结论」）而非求助症状，反问会对抗明确指令。
func (r *IntentRouter) HasExplicitRouteWord(lower string) bool {
	en := r.enabled()
	for _, e := range r.table.Entries() {
		if e.RoutePriority == "P0" || !en(e.Slug) {
			continue
		}
		for _, kw := range e.RouteKeywords {
			if agents.KeywordHit(lower, kw) {
				return true
			}
		}
	}
	return false
}

// suppressedHit 词表层被 LLM 抢跑的命中（分歧仲裁与留痕的数据载体）。
type suppressedHit struct{ kw, slug, prio string }

// ruleExcluded 输入含本条硬规则的任一非处置构式即 true（ex 携带首个命中的构式）。
// 仅作决策树留痕用——命中判定以 KeywordHitExcept 的位置感知结果为准。
func ruleExcluded(lower string, rule keywordRule) (excluded bool, ex string) {
	for _, e := range rule.Excludes {
		if agents.KeywordHit(lower, e) {
			return true, e
		}
	}
	return false, ""
}

// suppressedKeywordHits LLM 胜出后的词表命中全量收集（route_keywords + want_plan_keywords，
// 跳过 P0——守门在 LLM 之前；插拔被禁条目不可作仲裁落点，直接排除）。
func (r *IntentRouter) suppressedKeywordHits(lower string, en func(string) bool) []suppressedHit {
	var hits []suppressedHit
	for _, e := range r.table.Entries() {
		if e.RoutePriority == "P0" || !en(e.Slug) {
			continue
		}
		for _, kw := range e.RouteKeywords {
			if agents.KeywordHit(lower, kw) {
				hits = append(hits, suppressedHit{kw: kw, slug: e.Slug, prio: e.RoutePriority})
			}
		}
		for _, kw := range e.WantPlanKeywords {
			if agents.KeywordHit(lower, kw) {
				hits = append(hits, suppressedHit{kw: kw, slug: e.Slug, prio: e.RoutePriority})
			}
		}
	}
	return hits
}

// arbitrate 分歧仲裁：被抢跑词表命中里挑严格更高优先级（rank 更小）者；同级/更低不翻
// LLM 决策。多个高优先级命中按登记序取首个（与词表扫层语义一致）。
func arbitrate(sups []suppressedHit, llmPriority string) *suppressedHit {
	llmRank, ok := agents.PriorityRank(llmPriority)
	if !ok {
		return nil
	}
	var best *suppressedHit
	for i := range sups {
		rank, ok := agents.PriorityRank(sups[i].prio)
		if !ok || rank >= llmRank {
			continue
		}
		if best == nil || rank < agentPriorityRank(best.prio) {
			best = &sups[i]
		}
	}
	return best
}

// agentPriorityRank 包内优先级权重便捷封装。
func agentPriorityRank(p string) int {
	r, _ := agents.PriorityRank(p)
	return r
}

// ResolveClarify 澄清回答的确定性衔接（clarify 有状态化）：按上一轮反问的消歧关键词取
// 规则，跳过 clarify 分支（"*" 兜底反问不是可选答案），逐支与回答做 context 匹配，命中
// 即返回目标。回答含序数指代（「第一个」「第2个」）时按分支序号直取——序号顺序与反问
// 选项（Decision.Options，即 YAML 分支序）一致。回答不含任何分支上下文/序数 → false
// （调用方清掉挂起态走正常分类——用户可能已换话题）。此前这类回答全靠 LLM+history 兜，
// 确定性模式下直接降级自答。
func (r *IntentRouter) ResolveClarify(keyword, answer string) (slug, priority string, ok bool) {
	lower := strings.ToLower(answer)
	for _, rule := range r.table.DisambigRules() {
		if rule.Keyword != keyword {
			continue
		}
		// 可选分支（跳过 clarify 兜底反问）——序数解析与 context 匹配共用同一视图。
		var branches []DisambigBranch
		for _, c := range rule.Rules {
			if c.Action == "clarify" {
				continue
			}
			branches = append(branches, DisambigBranch{Context: c.Context, Target: c.Target})
		}
		if n, ok := clarifykit.OrdinalIndex(lower); ok {
			if n >= 1 && n <= len(branches) {
				c := branches[n-1]
				prio := "-"
				if e, ok2 := r.table.BySlug(c.Target); ok2 {
					prio = e.RoutePriority
				}
				return c.Target, prio, true
			}
			return "", "", false // 序号越界（「第五个」但只有两支）：放弃衔接
		}
		for _, c := range branches {
			if matchContext(lower, c.Context) {
				prio := "-"
				if e, ok2 := r.table.BySlug(c.Target); ok2 {
					prio = e.RoutePriority
				}
				return c.Target, prio, true
			}
		}
		return "", "", false
	}
	return "", "", false // 未知关键词（路由表已变更）：放弃衔接
}

// DisambigBranch 澄清衔接的可选分支视图（ResolveClarify 内部用）。
type DisambigBranch struct {
	Context []string
	Target  string
}

// ordinalIndex 解析回答里的序数指代——已沉淀 agentkit/clarify（v0.9.7，消歧衔接与
// 标准化反问两处消费者合一），本文件经 clarifykit.OrdinalIndex 调用。

// classifyDisambig 消歧层：命中 keyword 后按 rules 顺序取 context 交集非空者；
// "*" 兜底；action=clarify 时返回澄清决策。分支经过与命中留痕进 trace。
func (r *IntentRouter) classifyDisambig(lower string, trace *[]TraceNode, en func(string) bool) (Decision, bool) {
	if en == nil {
		en = func(string) bool { return true }
	}
	for _, rule := range r.table.DisambigRules() {
		if !agents.KeywordHit(lower, rule.Keyword) {
			continue
		}
		*trace = append(*trace, TraceNode{Layer: "disambig", Label: "消歧「" + rule.Keyword + "」",
			Hit: true, Detail: "命中消歧关键词，按上下文分流"})
		for _, c := range rule.Rules {
			if !matchContext(lower, c.Context) {
				continue
			}
			if c.Action == "clarify" {
				*trace = append(*trace, TraceNode{Layer: "disambig", Label: "上下文不足 → 澄清",
					Hit: true, Winner: true, Detail: c.Note})
				return Decision{Priority: "P5", Target: TargetSelf, Action: "clarify", Question: c.Note,
					Clarify: rule.Keyword,
					Options: clarifyOptions(rule),
					Slots:   Slots{SlotAction: {Value: "clarify", Source: "disambig", Evidence: rule.Keyword}},
					Reason:  "消歧「" + rule.Keyword + "」无法判定：" + c.Note, Source: "disambig"}, true
			}
			// 插拔闸门：target 被禁 → 跳过该分支（落 "*" 兜底或下一规则），spec §4 闸门 2。
			if !en(c.Target) {
				*trace = append(*trace, TraceNode{Layer: "plug", Label: "插拔闸门（消歧分支）",
					Detail: c.Target + " 已停用，跳过本分支"})
				continue
			}
			priority := "-"
			if e, ok := r.table.BySlug(c.Target); ok {
				priority = e.RoutePriority
			}
			*trace = append(*trace, TraceNode{Layer: "disambig", Label: "「" + rule.Keyword + "」→ " + c.Target,
				Hit: true, Winner: true, Target: c.Target, Detail: c.Note})
			return Decision{Priority: priority, Target: c.Target,
				Reason: "消歧命中「" + rule.Keyword + "」（" + c.Note + "）", Source: "disambig"}, true
		}
	}
	return Decision{}, false
}

// matchContext context 与输入取交集非空即命中；"*" 为兜底；逐词走 KeywordHit（含否定守门）。
func matchContext(lower string, context []string) bool {
	if len(context) == 1 && context[0] == "*" {
		return true
	}
	for _, w := range context {
		if agents.KeywordHit(lower, w) {
			return true
		}
	}
	return false
}

// clarifyOptions 消歧规则的可枚举选项（跳过 clarify 兜底分支）：Label 取分支 note
// （YAML 人工撰写的短语，如「安全审计」，本身含分支上下文词——作为回答可直接被
// ResolveClarify 的 context 交集匹配），确保回答可枚举、前端可出快捷应答按钮。
func clarifyOptions(rule agents.DisambigRule) []ClarifyOption {
	var opts []ClarifyOption
	for _, c := range rule.Rules {
		if c.Action == "clarify" || c.Target == "" {
			continue
		}
		label := c.Note
		if label == "" {
			label = c.Target
		}
		opts = append(opts, ClarifyOption{Label: label, Target: c.Target})
	}
	return opts
}

// chainPinnedEscape 链会话追问出域判定（2026-09-28 拍板方案 B）：概念题（conceptQuestion
// 构式）或显式路由词命中 → 逃逸链直派落全量决策链；其余追问保持链语义（重跑整链）。
func chainPinnedEscape(lower string, hasRouteWord bool) bool {
	return conceptQuestion(lower) || hasRouteWord
}
