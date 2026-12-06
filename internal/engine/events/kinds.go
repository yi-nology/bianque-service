// Package events 是事件面的**唯一出口**（批次五百一十）。
//
// 上游 eventbus.Event.Payload 是 map[string]any（外部仓，类型改不了），于是本仓
// 每个发布点都在手搓键名——同一事件类型的键面在多处漂移、前端只能 Record<string, unknown>
// 盲猜。本包做两件事收口：
//
//  1. kinds.go 登记「本仓会发布/消费的全部事件类型」。TS 侧的 EventKind 联合由
//     `make event-gen` 从 All() 生成 —— 这张表就是前端类型面的上游。
//  2. payload.go 提供每类事件的**唯一构造器**：载荷键面因此有 Go 侧可读声明，
//     且 `make event-check` 能拦住绕过构造器的裸 map[string]any 字面量。
//
// 值一律引用上游常量（不复制字面量）：上游改值本表自动跟随，不会出现
// 「Go 用新值、TS 联合用旧值」的静默分叉。
package events

import "github.com/yi-nology/goagent-kernel/eventbus"

// all 事件类型全量表。新增事件类型：上游 eventbus 加常量 → 在此登记一行 →
// make event-gen（生成前端 EventKind 联合）。
// 覆盖门禁见 kinds_test.go 的 TestVocabCoversEveryReference：仓内引用了未登记的
// 常量即红（否则前端 EventKind 联合缺一条，未知帧静默落 unknown 桶）。
//
// 排序键是**上游常量名**（不是值）：生成物里 'text' 排在最前即由此而来
// （EventAgentText），不是排序 bug——请勿按值重排，那会让 diff 与登记行错位。
var all = []string{
	eventbus.EventAgentText,
	eventbus.EventAlertReceived,
	eventbus.EventAlertRouteCreated,
	eventbus.EventAlertRouteDeleted,
	eventbus.EventAlertRouteToggled,
	eventbus.EventAlertRouteUpdated,
	eventbus.EventApprovalDecided,
	eventbus.EventApprovalExpired,
	eventbus.EventApprovalRequested,
	eventbus.EventArtifactRegistered,
	eventbus.EventAttemptRetried,
	eventbus.EventAutomationCreated,
	eventbus.EventAutomationDeleted,
	eventbus.EventAutomationFired,
	eventbus.EventAutomationSuggested,
	eventbus.EventAutomationToggled,
	eventbus.EventAutomationTriggered,
	eventbus.EventAutomationUpdated,
	eventbus.EventChainCondition,
	eventbus.EventChainCreated,
	eventbus.EventChainDeleted,
	eventbus.EventChainExecuteBlocked,
	eventbus.EventChainGateRequested,
	eventbus.EventChainNode,
	eventbus.EventChainNotifySkipped,
	eventbus.EventChainParallel,
	eventbus.EventChainToggled,
	eventbus.EventChainTriggered,
	eventbus.EventChainUpdated,
	eventbus.EventClarifyAsked,
	eventbus.EventContextComposition,
	eventbus.EventContextPressure,
	eventbus.EventCredentialCreated,
	eventbus.EventCredentialDeleted,
	eventbus.EventCredentialTested,
	eventbus.EventCredentialToggled,
	eventbus.EventCredentialUpdated,
	eventbus.EventCredentialUsed,
	eventbus.EventCredentialsStaged,
	eventbus.EventDispatchDenied,
	eventbus.EventExecutionDegraded,
	eventbus.EventExecutionDryrun,
	eventbus.EventExpertToggled,
	eventbus.EventExpertsReloaded,
	eventbus.EventGoalCompleted,
	eventbus.EventGoalSet,
	eventbus.EventGoalVerified,
	eventbus.EventHistoryCompacted,
	eventbus.EventImChannelCreated,
	eventbus.EventImChannelDeleted,
	eventbus.EventImChannelTested,
	eventbus.EventImChannelToggled,
	eventbus.EventImChannelUpdated,
	eventbus.EventIntentRouted,
	eventbus.EventLLMUsage,
	eventbus.EventMCPPoolError,
	eventbus.EventMemoryRecalled,
	eventbus.EventModelFallback,
	eventbus.EventOperationAudited,
	eventbus.EventPtcRun,
	eventbus.EventQueueAbandoned,
	eventbus.EventQueueRemoved,
	eventbus.EventReasoning,
	eventbus.EventReasoningDelta,
	eventbus.EventRemediationExecuted,
	eventbus.EventReportDelta,
	eventbus.EventReportSuperseded,
	eventbus.EventReportValidated,
	eventbus.EventReportViolation,
	eventbus.EventSessionCancelRequested,
	eventbus.EventSessionCreated,
	eventbus.EventSessionFinished,
	eventbus.EventSkillUpdated,
	eventbus.EventSpawnFinished,
	eventbus.EventSpawnStarted,
	eventbus.EventStepFinished,
	eventbus.EventStepStarted,
	eventbus.EventTextDelta,
	eventbus.EventTodoUpdated,
	eventbus.EventToolCall,
	eventbus.EventToolIdentityViolation,
	eventbus.EventToolPairingLeak,
	eventbus.EventToolResult,
	eventbus.EventTurnEnded,
	eventbus.EventTurnStarted,
	eventbus.EventUserInput,
	eventbus.EventVerdictJudged,
}

// 本仓自有事件类型：上游 eventbus 无对应常量，值在本仓单源声明。
// 它们同样是**事件类型**（进 bq_event 的 type、被 service 层按类型分支消费），
// 因此必须进 All()——否则前端 EventKind 联合缺这几条，帧落 unknown 桶。
//
// 为什么不用裸字符串字面量：发布点写成字面量时，改值要靠人记得每一处；
// 常量让「改了类型名」变成编译错误而不是前端静默丢帧。
const (
	// KindApprovalDelegated 审批权委派（批C3：ApprovalSvc.Delegate 发布）——pending 单
	// 的决策权从 from 转交给 delegate_to（零 DDL：委派事实只落本事件投影，DelegatedTo
	// 从 bq_event 取最新一帧的 delegate_to）。
	KindApprovalDelegated = "approval_delegated"
	// KindApprovalExecuteRequested plan 档「批准并执行」意图（批F1：ApprovalSvc.Decide
	// 发布）——decision=approved 且请求携带 execute=true 时落帧（载荷 approval_id；
	// 引擎 plan.go 获批分支读本投影决定走 ExecuteAndVerify 还是 FinalizePlanOnly）。
	// 与 delegate 同款零 DDL 纪律：意图事实只落 bq_event，bq_approval 不加列。
	KindApprovalExecuteRequested = "approval_execute_requested"
	KindExecutionError           = "execution_error"  // 受审执行失败（executors.RealRun 发布）
	KindExecutionResult          = "execution_result" // 受审执行结果（executors.RealRun 发布）
	KindSchemaViolation          = "schema_violation" // 工具返回违反声明 schema（executors.checkSchema）
	// KindNoWaitBlocked 路由角色的一次阻塞等待被工具层拒绝（方案 §5.4 noWait guard）。
	// 刻意是「拒绝留痕」而不是「工具报错」：闸回的是文本观察（模型可自纠），
	// 所以这条事件是「平台拦了一次调用」，不是「工具坏了」。
	KindNoWaitBlocked = "nowait_blocked"
	// KindEffectAlert 副作用队列告警（方案 §4.2）：连续失败达阈值 / 单条转死信。
	// 平台级（无会话归属）——队列是进程级后台件，它坏了不属任何一次请求；
	// 而「报告卡再也不会发出去」这件事必须有人看得见，不能只写日志。
	KindEffectAlert = "effect_alert"
	// KindMandateRevoked 授权唤醒被重校验拒绝（service/session mandate 重校验面发布；
	// 批728 单源回填——此前 service 层手写常量绕过本表，前端词表缺帧落 unknown 桶，
	// 批727 控制台走查实弹「未知事件 1 类」芯片）。
	KindMandateRevoked = "mandate_revoked"
	// KindMandateWeak 放行了，但该会话的授权依据缺失或本就为 ignore（显形）。
	KindMandateWeak = "mandate_weak"
	// KindSessionPaused / KindSessionResumed 运行暂停/继续（#28 对标 LoopForge LOOP
	// pause/resume）：暂停事件在波次边界真正让行时发布（Pause API 只落状态），恢复
	// 事件在引擎观察到 resumed 后发布——时间线因此反映「实际停在哪一波」，而不是
	// 「用户何时点的按钮」。
	KindSessionPaused  = "session_paused"
	KindSessionResumed = "session_resumed"
	// KindApprovalReworkRequested 人工闸门退回重跑（#26）：审批驳回 + 以 target_node
	// 为起点续跑的事实投影（approval_id/target_node/by/note）。
	KindApprovalReworkRequested = "approval_rework_requested"
	// KindChainRouteDecided 边级条件路由决策（#27）：selected/not_selected/unresolved
	// 三张清单，运行详情/拓扑据此显示「为什么走这条边」。
	KindChainRouteDecided = "chain_route_decided"
)

// owned 本仓自有事件类型（单源在上的 const 块；按值排序，与上游区不混排）。
var owned = []string{
	KindApprovalDelegated,
	KindApprovalExecuteRequested,
	KindEffectAlert,
	KindExecutionError,
	KindExecutionResult,
	KindMandateRevoked,
	KindMandateWeak,
	KindNoWaitBlocked,
	KindSchemaViolation,
	KindSessionPaused,
	KindSessionResumed,
	KindApprovalReworkRequested,
	KindChainRouteDecided,
}

// Owned 返回本仓自有事件类型的副本（发布点用这些常量，勿写裸字符串）。
func Owned() []string {
	out := make([]string, len(owned))
	copy(out, owned)
	return out
}

// All 返回全量事件类型的副本（调用方改不到本表）。上游区在前、自有区在后。
func All() []string {
	out := make([]string, 0, len(all)+len(owned))
	out = append(out, all...)
	out = append(out, owned...)
	return out
}
