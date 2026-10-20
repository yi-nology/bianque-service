// Package contract 编排契约面（scheduler 拆包的唯一跨包边界）。
//
// 为什么是独立包：internal/engine/scheduler 原为 24k 行单包，god object 已按职责
// 分解成 14 个「簇」（publisher/dispatch/flow/plan/verify/clarify/generalist/
// adjudicate/compact/finalize/recovery/queue/pressure/target/intent），但**同包**意味着
// 任何簇都能摸到任何簇的私有成员——「高内聚低耦合」只是注释，不是约束。
//
// 拆包的真实障碍是**簇间存在类型级强连通分量**：flow↔dispatch、flow↔plan、
// flow↔verify、flow↔adjudicate、clarify→generalist→dispatch→flow→verify→clarify。
// 直接一簇一包必然成 import 环。
//
// 解法（对齐 agent-harness/contract 的形态）：**把跨簇契约抽到这个 leaf 包**——
//  1. 各簇之间互相需要的能力，用**窄接口**在本包声明（消费者侧声明，宿主适配器实现）；
//  2. 跨簇共享的数据类型（Decision/Slots/StepCall…）在本包定义；
//  3. 各簇包只依赖本包，不依赖彼此 → 包级依赖图成 DAG，环被打断在契约层。
//
// 本包纪律（与 agent-harness contract 同款）：
//   - 本包**不依赖任何 bianque 内部包**（leaf）：只依赖 model/agents/repo/protocol 等；
//   - 本包**不放实现**，只放类型与接口；
//   - 接口方法一律**导出**（跨包实现要求：未导出方法名只在本包可实现）。
//
// 本包内的**三类文件**（找东西各有一个去处）：
//   - faces.go —— 跨簇能力面（宿主面 + 各簇窄接口）；
//   - 各类型文件（decision / slots / guide / state / gate / pending / reads / errors /
//     deps / limits / conv_mode）—— 跨簇传递的数据类型与词表；
//   - tools.go —— 极小的共享工具（脱钩 ctx / 超时预算 / 系统提示防伪包裹 …）。
package contract

import (
	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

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

// 路由组词表（handle.go 装配面 + dispatch 路由面共用；跨簇共享词表进契约包）。
const (
	// RouteGroupTooling 工具组（装配/工具面直派）。
	RouteGroupTooling = "tooling"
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

// DemoteClarifyWinners 把 Trace 中既有 winner 节点降级（渲染契约：决策树恰一个 winner；
// 反问消解轮会先产生分类自身 winner、再由恢复/槽位逻辑追加节点——双 winner 让前端下钻
// 与「被抢跑分支」统计失真，实弹审计发现）。
//
// 放契约包的理由：它是对 Decision 的纯变换，被澄清、目标、标准化三个簇共同调用。
func DemoteClarifyWinners(dec *Decision) {
	for i := range dec.Trace {
		dec.Trace[i].Winner = false
	}
}
