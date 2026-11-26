package contract

// 跨簇能力面（全部窄接口集中于此）。
//
// 本包纪律：只放**类型、接口**与**极小的零依赖共享工具**（tools.go），不放实现。
// 拆成三类文件后，「找接口 / 找类型 / 找小工具」各有一个去处：
//
//   - faces.go（本文件）——跨簇能力面：宿主面（Base / PublisherAware / Publisher /
//     IntentFace）与各簇能力面（Flow / Adjudicator / Generalist / Dispatcher /
//     Planner / Verifier / Clarifier / TargetResolver / Compactor / Queue /
//     Finalizer / PressureMonitor）。**每簇只暴露它的真实跨簇调用面**，
//     簇内私有面不进这里（那是簇自己的 Core）。
//   - 各类型文件（decision / slots / guide / state / gate / pending / reads /
//     errors / deps / limits / conv_mode）——跨簇传递的数据类型与词表。
//   - tools.go——极小的共享工具（DetachedCtx / ExecTimeout / SystemReminder …）。
//
// 窄接口不是「越小越好」，是「**够用且不含实现**」：它必须覆盖真实的跨簇调用面，
// 否则簇解不开；也不必多声明——**单消费者的能力面不是跨簇边界**，该待在自己的簇里
// （见 queue.Core / publish.Core / compact.Core 的就地声明）。

import (
	"context"

	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"github.com/cloudwego/eino/components/tool"
	akllm "github.com/oagentkit/llm"
	"github.com/oagentkit/rag"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/oagentkit/goagent-kernel/protocol"
	"github.com/oagentkit/toolgate/policy"
)

// ── 宿主面 ────────────────────────────────────────────────────────────

type Base interface {
	// Deps 当前生效依赖集（指针语义：读侧不拷贝，避免大结构体复制）。
	Deps() *Deps
	// Logf 错误档日志（引擎侧告警出口）。
	Logf(format string, args ...any)
	// LogWarn 告警档日志（降级/回落这类「已自愈但需留痕」的场景）。
	LogWarn(format string, args ...any)
}

// PublisherAware 编排簇的公共索取面：宿主基础能力 + 事件出口。
//
// 为什么单独抽一个组合而不是让每个簇各自内嵌：编排面十来个簇**都要发事件**
// （Pub/StepFinished 是跨簇最热依赖，110+ 调用点），逐个内嵌两个接口会
// 让每个簇的 Core 声明都长一样——组合接口把这份重复收在一处，
// 新增编排簇时直接内嵌它。

type PublisherAware interface {
	Base
	// Publisher 事件发布面（跨簇最热依赖）。
	Publisher() Publisher
}

// ── 簇间能力面（消费者侧窄接口）────────────────────────────────────────

// Publisher 事件发布面：脱敏 → 落库 → 总线广播 → Hub 直投，三出口同源。
//
// 跨簇最热的依赖（60+ 调用点）——故本接口是**跨包契约的第一公民**：
// 任何簇要发事件，只需认这两个方法，不认 publisher 的实现。

type Publisher interface {
	// Pub 会话/环节事件主出口（载荷脱敏在落库与 SSE 同一处完成）。
	Pub(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any)
	// PubEvent 构造器路径入口（批次五百一十）：载荷由 internal/engine/events
	// 的唯一构造器产出，实现侧只做三段解构转交 Pub。
	//
	// 为什么也在契约面声明而不是让调用方直接调具体实现：跨簇只认契约是本包的
	// 既定纪律（实现 publish.Publisher 不外泄）；且类型化入口必须能被所有簇用，
	// 否则「新增事件必须走构造器」这条约束只对 flow 一簇成立。
	PubEvent(sessionID, caseID string, stepID *uint64, ev events.Event)
	// StepFinished 环节收口事件（step_finished）：前端据此即时刷新环节状态/耗时。
	StepFinished(sessionID, caseID string, stepID uint64, agent, status string)
	// Publish 旁路面事件出口（watchdog 配对泄漏告警等）：复用同一脱敏落库+SSE 广播路径，
	// 避免旁路组件各自拼 InsertEvent+Broadcast（脱敏语义分叉）。
	Publish(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any)
	// PublishOperationAudited 工具面审计事件出口（runner auditEmitter 回调）。
	PublishOperationAudited(sessionID, caseID string, stepID uint64, toolName string,
		dec policy.Decision, mode policy.Mode)
	// Gate 操作审计门缺省兜省（未装配 PolicyGate 时给内置 confirm 语义基座）。
	Gate() *policy.Gate
}

// IntentFace 意图路由面：宿主装配的路由器能力（决策链 + 槽位探针 + 显式路由词）。
//
// 为什么是接口而不是具体类型：装配集 Deps 位于本包，而路由器实现位于 intent 包
// （intent 依赖本包的 Decision/Slots）——具体类型会成环，接口面是唯一无环解。

type IntentFace interface {
	// Classify 分类判定（追问轮走 history 面）。
	Classify(ctx context.Context, input string, history ...string) Decision
	// ClassifyPinned 粘性钉住面分类（候选受限）。
	ClassifyPinned(ctx context.Context, input, pinned string, history ...string) Decision
	// HasExplicitRouteWord 输入含显式路由词（复合短语）。
	HasExplicitRouteWord(ctx context.Context, lower string) bool
	// ResolveClarify 消歧承接：按挂起词表回查落点。
	ResolveClarify(keyword, answer string) (slug, priority string, ok bool)
	// SlotProbe 目标类型槽位探针（词面抓不住的目标表述兜底）。
	SlotProbe(ctx context.Context, input string) (Slots, bool)
	// GeneralistRoutable 当前输入是否可由通用顾问承接。
	GeneralistRoutable(enabled func(string) bool) bool
	// Enabled 当前插拔视图的命中判定函数（nil = 全启用）。
	Enabled() func(string) bool
	// SetSemanticFace 语义面装配/重建（nil embedder = 卸载；治理热应用缝）。
	SetSemanticFace(embedder rag.Embedder, minScore float64, queryInstr string) error
}

// ── 簇间能力面（消费者侧窄接口）────────────────────────────────────────

type Queue interface {
	// QueuedInputs 本会话待消费排队条目。
	QueuedInputs(ctx context.Context, sessionID string) []model.SessionInput
	// AbandonQueue 放弃排队条目（会话失败/终态时清算）。
	AbandonQueue(ctx context.Context, db *gorm.DB, sess *model.Session, reason string)
	// BudgetState 自动续跑预算状态（是否还有预算、耗尽原因）。
	BudgetState(sess *model.Session) (string, bool)
	// FinalizeBudgetExhausted 预算尽的收敛（本轮产物保留落报告 + 终态 + 需人工跟进）。
	FinalizeBudgetExhausted(ctx context.Context, db *gorm.DB, sess *model.Session,
		final *protocol.Report, reason string) (string, error)
	// InterruptedStepsNote 中断环节说明（写进终报正文）。
	InterruptedStepsNote(ctx context.Context, db *gorm.DB, sessionID string, includeRunning bool) string
}

// Finalizer 收尾面窄接口（会话终态落库）：恢复面消费。
//
// 恢复面在收敛中断会话时借收尾面落终态（不自己写终态——终态协议单源在收尾面）。

type Finalizer interface {
	// FinalizeCancelled 取消路径收尾（终态 + 终报 + 排队清算）。
	FinalizeCancelled(db *gorm.DB, sess *model.Session, extra map[string]any)
	// FinalizeSteered 接管路径收尾（终态 + 终报 + 排队清算）。
	FinalizeSteered(ctx context.Context, db *gorm.DB, sess *model.Session) (string, error)
	// FinalizeTimedOut 超时路径收尾（timed_out 终态，先于停机分支）。
	FinalizeTimedOut(ctx context.Context, db *gorm.DB, sess *model.Session, final *protocol.Report) (string, error)
	// FinalizeTaskError 编排失败收尾（按 Cause 四分：接管/取消/超时/停机）。
	FinalizeTaskError(ctx context.Context, db *gorm.DB, sess *model.Session, err error) (string, error)
	// FinalizeTaskSuccess 编排成功收尾（终态 + 排队续跑 + 目标驻留 + needs_review 复核）。
	FinalizeTaskSuccess(ctx context.Context, db *gorm.DB, sess *model.Session, final *protocol.Report) (string, error)
}

type Clarifier interface {
	// RouteInput 路由决策段：澄清衔接 → 目标面 → 标准化反问 → 自主消解 → 记忆先读 →
	// 粘性锚点回写 → 路由事件留痕 → 标准化/调度上下文/评估口径注记注入。
	// 返回（注入注记后的）flowInput 与本轮决策。
	RouteInput(ctx context.Context, db *gorm.DB, sess *model.Session,
		input, history, flowInput string) (string, Decision)
	// ModeDecision 会话模式分诊（零值决策=回落既有路由）。
	ModeDecision(ctx context.Context, sess *model.Session) Decision
	// MetaQuestionDecision 平台元问题短路（身份/模型/配置类问句零环节直答）。
	MetaQuestionDecision(input string) Decision
	// ChitchatDecision 寒暄客套短路（问候/感谢/道别/玩笑零环节直答）。
	ChitchatDecision(input string) Decision
	// SupervisorDecide 督导续跑决策（continue/reassign/escalate/finish；失败 fail-open）。
	SupervisorDecide(ctx context.Context, sess *model.Session,
		tgt *model.SessionTarget, finalReport string) SupervisorDecision
}

// SupervisorDecision 调度员决策（四选一）：动作、改派目标、理由。
//
// 为什么进契约包：产它在澄清簇、用它在治理闭环簇（目标续跑面）——跨包传递的类型必须
// 住在契约包，否则产方与用方互相 import。

type TargetResolver interface {
	// MaybeTargetClarify 待确认会话的目标反问（命中即改写为 clarify 决策）。
	MaybeTargetClarify(ctx context.Context, db *gorm.DB, dec *Decision,
		sess *model.Session, input, lower string) bool
	// MaybeTargetMigrate 已定目标会话的多轮迁移。
	MaybeTargetMigrate(ctx context.Context, db *gorm.DB, dec *Decision,
		sess *model.Session, lower, history string)
	// ResolveTargetStep 目标反问的回答消解（返回澄清步骤或已消解）。
	ResolveTargetStep(ctx context.Context, db *gorm.DB, sess *model.Session,
		state, answer, lower, orig, wp string) TargetStep
	// NoneScopeTarget 该落点是否为无目标域（none-scope）的外部系统专家。
	NoneScopeTarget(target string) bool
	// TargetEscapeMistarget 逃逸轮的新落点是否错域（应恢复原落点）。
	TargetEscapeMistarget(newTarget, orig string) bool
}

type Planner interface {
	// MaybeSubmitDirectPlan 编目强制门下的直提路径（免提审面）。
	MaybeSubmitDirectPlan(ctx context.Context, sess *model.Session, target string,
		final *protocol.Report) (*protocol.Report, error)
	// PlanAndApprove 出方案并提审（返回最终报告）。
	PlanAndApprove(ctx context.Context, sess *model.Session, input string,
		artifacts []protocol.Report) (*protocol.Report, error)
	// SubmitForApproval 提审（返回 approvalID / 决策备注 / 落库报告）。
	SubmitForApproval(ctx context.Context, sess *model.Session, plan *protocol.Report,
		planStep *model.CaseStep) (string, string, *protocol.Report, error)
	// RunApprovalGate 审批闸门环节统一生命周期。
	RunApprovalGate(ctx context.Context, sess *model.Session, sp ApprovalGateSpec) (*GateOutcome, error)
	// ExecuteAndVerify 执行已批准方案并做后验验证。
	ExecuteAndVerify(ctx context.Context, sess *model.Session, planStepID uint64,
		approvalID string, plan *protocol.Report, token string) (*protocol.Report, error)
	// FinalizePlanOnly 计划收尾（不执行）。
	FinalizePlanOnly(plan *protocol.Report) *protocol.Report
	// ConsumeSessionGrant 核销会话级执行授权。
	ConsumeSessionGrant(ctx context.Context, sess *model.Session, approvalID, requestType string, riskLevel int)
}

// RecoveryOutcome 后验校验的产出（证据 + 是否降级 + 说明）。
//
// 跨簇共享类型：治理闭环簇消费它（决定「已验证」还是「降级放行」）。

type Verifier interface {
	// ApplyCuratedChange 编目强制门：把已批准方案的变更块落库。
	ApplyCuratedChange(plan *protocol.Report) error
	// BuildExecutor 装配已批准方案的执行器（凭据 + 目标 + 工具面）。
	BuildExecutor(ctx context.Context, sess *model.Session, approvalID string,
		plan *protocol.Report) (tool.InvokableTool, string, error)
	// VerifyRemediation 补救后验验证（证据 + 降级与否）。
	VerifyRemediation(ctx context.Context, sess *model.Session, plan *protocol.Report) RecoveryOutcome
	// GoalContinuationPrompt 目标核验续跑提示词（目标未达成时给的续跑指令）。
	GoalContinuationPrompt(tgt *model.SessionTarget, sess *model.Session) string
	// TryGoalContinuation 目标核验续跑（目标未达成时给一次续跑指令）。
	TryGoalContinuation(ctx context.Context, db *gorm.DB, sess *model.Session,
		orchestraCtx context.Context, finalReport string, seq int) (string, bool, error)
}

type Flow interface {
	// RunAgentStep 执行一个 agent 环节（建行 + 跑模型 + 落报告）。
	RunAgentStep(ctx context.Context, sess *model.Session, parent *uint64, seq int,
		caller, slug, stepType, instruction string, depth int, artifacts []protocol.Report,
		opts ...StepOpt) (*model.CaseStep, *protocol.Report, error)
	// CollectSnapshot 采集性能快照（治理闭环的证据面之一）。
	CollectSnapshot(ctx context.Context, host string) string
	// OpenFlowStep 开一个编排环节行（建 created 行并回填 stepID）。
	OpenFlowStep(ctx context.Context, sess *model.Session, slug, label string) (uint64, error)
	// FanoutReports 扇出子环节并发执行并回收报告。
	FanoutReports(ctx context.Context, sess *model.Session, stepID *uint64,
		parentSlug string, children []FanoutChild) []protocol.Report
	// FinalizeStepReport 环节收尾（终态事件 + 报告归一）。
	FinalizeStepReport(ctx context.Context, sess *model.Session, stepID uint64,
		agentSlug string, report *protocol.Report, validated map[string]any)
	// FilterDisabled 过滤掉已停用的子环节（全局插拔 ∧ 本人作用域，批次六百二十六）。
	FilterDisabled(ctx context.Context, children []FanoutChild) ([]FanoutChild, []string)
	// SimpleAgentFlow 单专家直派流（直派专家 / 问答 / websearch 调研）。
	SimpleAgentFlow(ctx context.Context, sess *model.Session, slug, input string) (*protocol.Report, error)
	// FaultChain 故障诊断链（并行专业诊断 → N→1 聚合 → 方案 → 审批 → 执行 → 验证）。
	FaultChain(ctx context.Context, sess *model.Session, input string, wantPlan bool) (*protocol.Report, error)
	// PatrolFlow 巡检编排（并行多域只读采集 → 异常项聚合）。
	PatrolFlow(ctx context.Context, sess *model.Session, input string) (*protocol.Report, error)
	// HealthcheckFlow 健康检查确定性管道（不经意图路由）。
	HealthcheckFlow(ctx context.Context, sess *model.Session, input string) (*protocol.Report, error)
	// RunPackChain 包链编排（按链定义逐节点执行）。
	RunPackChain(ctx context.Context, sess *model.Session, flowInput, rawInput string,
		ch *agents.ChainDef, wantPlan bool) (*protocol.Report, error)
	// ToolsForServer 取某个 MCP server 的某几个工具（工具面装配）。
	//
	// 为什么进契约：受审执行通道（ask-ops run_approved_command）与执行后恢复确认
	// （ask-ops run_readonly_commands）都要「按 server + 工具名白名单」取到可调用
	// 工具——编排面内部怎么装配工具是实现细节，跨簇只需这一个入口。
	ToolsForServer(ctx context.Context, server string, allow []string) (tool.BaseTool, error)
}

// Adjudicator 裁决面（**判定与装配**：结论合议 + 选模悬空显形 + 语义面装配）。
//
// 三个关注点同属一簇（god object 分解第 14 簇的原始定义）：都是「读装配 → 判 → 留痕」
// 形状，且都只在编排面被消费一次。

type Adjudicator interface {
	// JudgeEnabled 该流是否启用结论合议。
	JudgeEnabled(flow string) bool
	// RunVerdictJudge 跑一轮合议裁决（LLM 只裁决，引擎侧全是硬防线）。
	RunVerdictJudge(ctx context.Context, sess *model.Session, parent *uint64,
		seq int, caller, flow, input, recSource string, reports []protocol.Report) *protocol.Report
	// CheckModelProfileFallback 轮级选模悬空检查 + 留痕（不炸会话，显形回落）。
	CheckModelProfileFallback(sess *model.Session)
	// ModelProfileKnown 模型档案是否在路由器快照内。
	ModelProfileKnown(name string) bool
	// ApplySemanticFace 语义面装配（治理覆盖热应用缝；nil embedder=卸载）。
	ApplySemanticFace(embedder rag.Embedder, minScore float64, queryInstr string) error
}

// FanoutChild 扇出子项（一次环节拆成多个子环节时的子项描述）。
//
// 跨簇共享：编排面（扇出执行）与通用顾问面（勘探扇出）都要用它。

type Generalist interface {
	// GeneralistFlow 通用顾问编排流（评估/咨询类开放问题的三棱镜勘探）。
	GeneralistFlow(ctx context.Context, sess *model.Session, input, flowInput string) (*protocol.Report, error)
	// AdviceHandoffDecision 建议交接判定（命中则改派/改模式）。
	AdviceHandoffDecision(ctx context.Context, sess *model.Session, input string) Decision
	// AssessModeNote 模式提示注记（澄清面消费：把「本轮为何是当前模式」写进决策）。
	AssessModeNote(dec Decision) string
}

// Dispatcher 专家调度面（派发策略 + 改派候选 + 粘性失败改派 + 出域/钉住判定）。
//
// 方法集按**跨簇真实调用面**收敛（不是「把整个 dispatcher 搬过来」）：编排面要问
// 改派候选与出域判定，通用顾问面要问链锚点，治理面要问钉住更新。

type Dispatcher interface {
	// ClassifyFor 出域/直派判定（领域专家 vs 链 vs 引擎编排面）。
	ClassifyFor(ctx context.Context, sess *model.Session, input, history string) Decision
	// FailoverCandidates 改派候选（按能力画像排序；无画像退化表序）。
	FailoverCandidates(ctx context.Context, from string, tried map[string]bool, sameDomain bool) []string
	// IsChainAnchor 落点是否为诊断链（链视图成员判定）。
	IsChainAnchor(slug string) bool
	// IsChainInView 链视图成员判定（仅成员，不含前缀兜底——停用链到不了该层）。
	IsChainInView(slug string) bool
	// StickyFailover 粘性失败改派（用同一组调用参数换专家重试）。
	StickyFailover(c StepCall, slug string, stepID uint64, runErr error) (*protocol.Report, error)
	// ToolingDispatch 落点是否走工具组装面（tooling 组）。
	ToolingDispatch(slug string) bool
	// UpdatePinned 钉住专家/链的更新（粘性锚点持久化）。
	UpdatePinned(ctx context.Context, db *gorm.DB, sess *model.Session, dec Decision)
}

// DispatchContextNote 调度上下文结构化注入（阶段一·交接载荷结构化）：意图槽位/目标端点
// 以结构段随 flowInput 下发——此前交接=裸文本拼接，槽位证据（target_kind/standard/plan）
// 只活在台账里，下游专家看不到。追加式不替换原文；反问轮不注入（调用方闸）。

type Compactor interface {
	// DialogueHistory 跨轮对话历史（此前各轮用户输入 + 压缩面槽位 + 上一轮系统结论）。
	DialogueHistory(ctx context.Context, sess *model.Session, curInput string) string
	// FoldHistoryOnOverwrite FinalReport 覆写前把旧结论折叠进压缩面（best-effort）。
	FoldHistoryOnOverwrite(db *gorm.DB, sess *model.Session)
	// FoldAndClearStaleReport **新轮开始**时处理上一轮终报：旧结论折叠进压缩面
	//（保留给下一轮 LLM 读）+ 清空终报位（读者不再看到上一轮结论）。
	//
	// ⭐ 为什么需要它（2026-10-30 实弹，生产环境）：终态续跑时 final_report **不清**
	// ⇒ 新轮在跑期间，读者读到的是上一轮的终报。实弹形态：恢复循环写了
	// 「## 会话失败…请重新发起」，而新轮其实正在跑 ⇒ 界面显示「已失败，请重新发起」
	// 与真实进展相反（用户据此以为要重来）。
	//
	// ⭐ 为什么是「先折叠再清」：裸清会**丢**上一轮结论（压缩面拿不到它 ⇒
	// 下一轮 LLM 看不到上一轮诊断 ⇒ 多轮对话质量退化）⇒ 顺序不可换。
	FoldAndClearStaleReport(db *gorm.DB, sess *model.Session)
	// StreamReportDeltas 定稿报告按行边界分片发布（节奏由真实网络到达驱动）。
	StreamReportDeltas(ctx context.Context, sessionID, caseID, markdown string)
	// PriceOf 按模型名匹配定价表估算单次调用成本，并返回计价状态
	// （「价格未知」与「成本为 0」不可区分——前者是账目缺口）。
	PriceOf(model string, prompt, completion int) (float64, akllm.PriceStatus)
	// CompactNow 手动强制压缩一轮（无视压力阈值；失败响亮返回）。
	CompactNow(ctx context.Context, db *gorm.DB, sessionID string) (bool, string, int, error)
}

type PressureMonitor interface {
	// MeasurePressure 估算本轮窗口压力（锚定真值 + 启发式取大）。
	MeasurePressure(db *gorm.DB, sessionID string, segs map[string]int, routeWindow int) PressureSnapshot
	// PubContextPressure 发布上下文压力事件（窗口占比过高的告警面）。
	PubContextPressure(sessionID, caseID string, stepID *uint64, agent string, p PressureSnapshot)
}

// TargetStep 目标反问的回答消解结果（目标簇产出，澄清簇消费）。
