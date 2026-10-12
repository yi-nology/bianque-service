// 意图路由契约类型（自 intent.go 拆出）：路由目标常量、决策树节点（TraceNode）、
// Decision 载荷与 LLM 面/目标结构。
package scheduler

import (
	"strings"
	"sync/atomic"

	agentkitrouter "git.enjoye.top/enjoydream/agentkit/router"
	model "github.com/cloudwego/eino/components/model"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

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
	TargetWebSearch         = "platform/websearch"  // P5 概念类兜底（websearch 配置了才派发；调度器内部直达）
	TargetSelf              = "self"                // 调度自答（P5 概念类）——未接检索时给引导话术
	TargetGeneralist        = "platform/generalist" // 通用顾问（批次一百八十三 双轨·通用轨）：评估/咨询类开放问题三棱镜勘探

)

// 轨道标记（批次一百九十六 R3 主件）：intent_routed payload.track——误路由率可观测
// 的量化地基（双轨分界「有无确定性承接」的落点侧口径）。general=无确定性承接落点
// （通用顾问/self 自答/websearch 调研——落点即通用轨最坏情况也只读安全）；其余=确定性轨。
const (
	TrackDeterministic = "deterministic"
	TrackGeneral       = "general"
)

// DecisionTrack 落点 → 轨道（payload 单源；调度调整 self→websearch 的改派在 payload
// 装配处已覆写 target，本函数按最终落点判）。
func DecisionTrack(target string) string {
	switch target {
	case TargetGeneralist, TargetSelf, TargetWebSearch, "":
		return TrackGeneral
	default:
		return TrackDeterministic
	}
}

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
// Hint（批次三百三十）：纯展示辅助提示（集群凭证的标签摘要「研发 · 10.44.56.107」），
// 消解语义只认 Label/序号——点选回传与词面匹配零受影响。
type ClarifyOption struct {
	Label  string `json:"label"`
	Target string `json:"target,omitempty"`
	Hint   string `json:"hint,omitempty"`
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
	Source     string          `json:"source"`               // keyword|keyword-hard|disambig|fallback|llm|clarify|pinned|mode|handoff|entry|semantic|meta|chitchat|supervisor|repair_handoff
	Slots      Slots           `json:"slots,omitempty"`      // 意图槽位（plan/action，含来源与证据；空 = 无槽位填充）
	Arbitrated bool            `json:"arbitrated,omitempty"` // LLM/词表分歧后高优先级词表仲裁胜出（观测计数用）
	Autonomy   string          `json:"autonomy,omitempty"`   // 自主面调整标记（批次一百六十一）：clarify_auto 消歧自动消解|term_skipped 标准化反问跳过|memory_hint 记忆先读接管
	Guide      *GuideCard      `json:"guide,omitempty"`      // 接入引导卡（批次一百八十六）：凭证配置构式确定性接引导，卡面随 intent_routed payload 下发
	Meta       *MetaAnswer     `json:"meta,omitempty"`       // 元问题直答卡（批次二百三十五）：问平台自身的问句确定性直答，卡面随 intent_routed payload 下发
	Chitchat   *MetaAnswer     `json:"chitchat,omitempty"`   // 寒暄客套直答卡（批次二百六十一）：问候/感谢/道别确定性直答，卡面随 intent_routed payload 下发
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
	{Name: SlotTask, Description: "任务性质：execute=要求动手执行/变更操作 | assess=评估可行性/方案建议/做法咨询类开放问题（如「能不能做X」「X怎么做」「值不值得」） | answer=纯知识问答；不确定时省略本槽"},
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

// IntentRouter 意图路由：硬规则 → 消歧（确定性）→ P0 守门 → 语义层（embedding，A 项）
// → LLM 选路（agentkit router，路由描述同源生成）→ 优先级关键词 → P6 症状兜底。
// mock/无 LLM 时直接走确定性路径（测试可重放）。语义面未装配时该层静默旁路。
// 追问轮（history!=""）走 followup 面（F 项）：候选=专家+链+concept（粘性会话再加
// stay），首轮与确定性部署维持原面。
// plug 插拔视图（平台化）：nil=全启用；各层命中判定前先过闸，被禁条目 miss 留痕 layer=plug。
type IntentRouter struct {
	face         atomic.Pointer[llmFace]      // LLM 语义面快照（nil=确定性模式）
	semFace      atomic.Pointer[semanticFace] // embedding 语义面快照（nil=层旁路，A 项）
	table        *agents.RoutingTable
	chatModel    model.BaseChatModel // SwapPlug 重建 LLM 候选面用
	plug         atomic.Pointer[agents.Plugboard]
	chainProbe   atomic.Value // func(string) bool 链视图成员探针（nil=退回 custom 前缀正则）
	chainCatalog atomic.Value // func() []ChainRoute 链候选目录（F 项追问轮选路面；nil=无链候选）
	minConf      atomic.Value // float64 LLM 分类置信度门槛（零值=未设，取 minLLMConfidence 缺省）
}

// ChainRoute 追问轮选路的链候选（F 项）：Slug/Desc/Priority 三元组由装配侧从链视图
// 派生（SetChainCatalog 注入 provider 而非快照——链启停运行时生效，无需重建 IntentRouter）。
type ChainRoute struct {
	Slug     string
	Desc     string
	Priority string
}

// minConfidence 当前门槛（未设置=缺省 0.6；conf intent.min_confidence 可配，批次一百一十八）。
func (r *IntentRouter) minConfidence() float64 {
	if v, ok := r.minConf.Load().(float64); ok && v > 0 && v < 1 {
		return v
	}
	return minLLMConfidence
}

// SetChainProbe 注入链视图成员判定（生产=Scheduler.IsChainInView，装配期接线）。
// 出域层的「绑定对象是链」判定与 classifyFor 直派分支必须同语义——探针化是为了
// 包声明链（非 custom 前缀）在两层拿到同一答案（2026-10-01 包链直派 bug 修复件）。
