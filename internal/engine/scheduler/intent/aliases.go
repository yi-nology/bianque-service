package intent

import (
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

// 契约面再导出（类型别名 = 编译期同一类型，跨包类型断言不失效）。
//
// 为什么要这一层：Decision/Slots 等载荷类型住在 contract 包（跨簇共享契约），
// 而 intent 包的算法代码与它们同处一包——用别名把契约类型「拉」进本包，
// 算法代码不必到处写 contract.X，契约包也不必反向依赖 intent。
type (
	Decision      = contract.Decision
	TraceNode     = contract.TraceNode
	ClarifyOption = contract.ClarifyOption
	Slot          = contract.Slot
	Slots         = contract.Slots
	GuideCard     = contract.GuideCard
	GuideType     = contract.GuideType
	MetaAnswer    = contract.MetaAnswer
)

// 路由目标常量再导出（契约单源在 contract 包）。
const (
	TargetPatrol            = contract.TargetPatrol
	TargetHealthcheck       = contract.TargetHealthcheck
	TargetSecurity          = contract.TargetSecurity
	TargetFault             = contract.TargetFault
	TargetLogAnalysis       = contract.TargetLogAnalysis
	TargetRootCause         = contract.TargetRootCause
	TargetAskOps            = contract.TargetAskOps
	TargetScriptAssistant   = contract.TargetScriptAssistant
	TargetTerminalAssistant = contract.TargetTerminalAssistant
	TargetKnowledgeBase     = contract.TargetKnowledgeBase
	TargetWebSearch         = contract.TargetWebSearch
	TargetSelf              = contract.TargetSelf
	TargetGeneralist        = contract.TargetGeneralist
)

// 槽位名常量再导出（契约单源在 contract 包）。
const (
	SlotPlan     = contract.SlotPlan
	SlotAction   = contract.SlotAction
	SlotStandard = contract.SlotStandard
	SlotTarget   = contract.SlotTarget
	SlotTask     = contract.SlotTask
)

// 任务性质槽位取值再导出（契约单源在 contract 包）。
const (
	TaskNatureExecute = contract.TaskNatureExecute
	TaskNatureAssess  = contract.TaskNatureAssess
	TaskNatureAnswer  = contract.TaskNatureAnswer
)

// 轨道标记与落点判定再导出。
const (
	TrackDeterministic = contract.TrackDeterministic
	TrackGeneral       = contract.TrackGeneral
)

// DecisionTrack 落点 → 轨道（契约单源在 contract 包）。
var DecisionTrack = contract.DecisionTrack

// withSlot 槽位写入（契约单源在 contract 包）。
var withSlot = contract.WithSlot
