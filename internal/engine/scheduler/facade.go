package scheduler

// 契约面再导出（门面：类型别名 + 常量/函数值别名）。
//
// 手法与 internal/service 拆包同款（沿用 agent-harness harness_facade.go）：
// **类型用别名**（type X = contract.X，编译期同一类型）——包装结构体会把「同一类型」
// 变成「两个类型」，跨包类型断言会静默失效（这是本轮拆包最易踩的坑）。
//
// 为什么门面只做再导出不做逻辑：门面一旦掺逻辑，就成了新的「杂物袋」，
// 拆包等于没拆——本仓的 service 拆包已验证过这条（杂物袋会重新长回来）。
//
// 外部调用面零改动：调度器外部消费方（run.go / service 层 / 控制台）仍看到
// scheduler.Deps / scheduler.Decision / scheduler.NewIntentRouter 等原名。
import (
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/adjudicate"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/intent"
)

// 契约类型再导出。
type (
	Deps               = contract.Deps
	Logger             = contract.Logger
	ApprovalGate       = contract.ApprovalGate
	ModelPricing       = contract.ModelPricing
	AttachmentInjector = contract.AttachmentInjector
	InputAttachment    = contract.InputAttachment
	CredentialTypeMeta = contract.CredentialTypeMeta
	GuideCard          = contract.GuideCard
	GuideType          = contract.GuideType
	MetaAnswer         = contract.MetaAnswer
	Decision           = contract.Decision
	TraceNode          = contract.TraceNode
	ClarifyOption      = contract.ClarifyOption
	Slot               = contract.Slot
	Slots              = contract.Slots
	StepCall           = contract.StepCall
	ChainRunState      = contract.ChainRunState
)

// 路由目标与轨道常量再导出。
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
	RouteGroupTooling       = contract.RouteGroupTooling
	TrackDeterministic      = contract.TrackDeterministic
	TrackGeneral            = contract.TrackGeneral
)

// 槽位常量再导出。
const (
	SlotPlan     = contract.SlotPlan
	SlotAction   = contract.SlotAction
	SlotStandard = contract.SlotStandard
	SlotTarget   = contract.SlotTarget
	SlotTask     = contract.SlotTask

	TaskNatureExecute = contract.TaskNatureExecute
	TaskNatureAssess  = contract.TaskNatureAssess
	TaskNatureAnswer  = contract.TaskNatureAnswer
)

// 会话级取消/超时原因再导出。
var (
	ErrUserCancelled   = contract.ErrUserCancelled
	ErrSteered         = contract.ErrSteered
	ErrSessionDeadline = contract.ErrSessionDeadline
)

// 截断链阈值再导出（契约单源在 contract 包）。
const (
	CapReasoning         = contract.CapReasoning
	CapToolArgs          = contract.CapToolArgs
	CapToolResult        = contract.CapToolResult
	CapUserInputEvent    = contract.CapUserInputEvent
	CapHistoryTurns      = contract.CapHistoryTurns
	CapHistoryTurn       = contract.CapHistoryTurn
	CapHistoryReport     = contract.CapHistoryReport
	CapSteerStepSummary  = contract.CapSteerStepSummary
	CapSteerReport       = contract.CapSteerReport
	CapVerifyReport      = contract.CapVerifyReport
	CapInterruptedDetail = contract.CapInterruptedDetail
	CapInterruptedTool   = contract.CapInterruptedTool
	MaxInterruptedTools  = contract.MaxInterruptedTools
	CapCompactSummary    = contract.CapCompactSummary
	CapCompactPending    = contract.CapCompactPending
	CapToolFinding       = contract.CapToolFinding
	MaxToolFindings      = contract.MaxToolFindings
	CapSnapshotSeg       = contract.CapSnapshotSeg
)

// DecisionTrack 落点 → 轨道（契约单源在 contract 包）。
var DecisionTrack = contract.DecisionTrack

// 裁决面词汇再导出（裁决簇已独立成包；外部测试与编排面仍按原名引用——
// 门面只做再导出，裁决实现不外泄）。
const (
	JudgeSlug      = adjudicate.JudgeSlug
	FlowFaultChain = adjudicate.FlowFaultChain
)

// 意图路由面再导出（路由实现已独立成 intent 包；本包只保留门面名）。
type (
	IntentRouter       = intent.IntentRouter
	DecisionFaceSpec   = intent.DecisionFaceSpec
	ChainRoute         = intent.ChainRoute
	SemanticConfusable = intent.SemanticConfusable
)

var (
	// NewIntentRouter 构造意图路由器（路由表 + chat model）。
	NewIntentRouter = intent.NewIntentRouter
	// DefaultSemanticMinScore cosine 近邻缺省下限（语义层加速件的过线阈值）。
	DefaultSemanticMinScore = intent.DefaultSemanticMinScore
	// DefaultDecisionTimeout 决策快路径缺省超时（覆盖端点冷加载；仍小于 LLM 面 60s）。
	DefaultDecisionTimeout = intent.DefaultDecisionTimeout
	// DefaultDecisionMinConfidence 决策快路径缺省采纳门槛（conf 未配 min_confidence 时用）。
	DefaultDecisionMinConfidence = intent.DefaultDecisionMinConfidence
)
