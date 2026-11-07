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

import "github.com/yi-nology/agent-harness/eventbus"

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

// All 返回全量事件类型的副本（调用方改不到本表）。
func All() []string {
	out := make([]string, len(all))
	copy(out, all)
	return out
}
