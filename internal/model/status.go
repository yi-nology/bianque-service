// status.go — 会话/审批状态与机器身份 creator 的单一常量源（批次二十七收敛）。
// 值即 DB 列与事件载荷的历史字面量，只增不改。环节（step）状态单一事实源在
// engine/statemachine.StepStatus（批次二十八起 scheduler 侧以 stepXxx 无类型别名消费，
// 裸字面量缺口已关）。
package model

import "strings"

// 会话状态（bq_session.status，见 models.go Session.Status 契约注释）。
const (
	SessionCreated         = "created"
	SessionRunning         = "running"
	SessionWaitingApproval = "waiting_approval"
	SessionSucceeded       = "succeeded"
	SessionFailed          = "failed"
	SessionCancelled       = "cancelled"
	SessionTimedOut        = "timed_out"
)

// 审批状态（bq_approval.status）。
const (
	ApprovalPending   = "pending"
	ApprovalApproved  = "approved"
	ApprovalRejected  = "rejected"
	ApprovalExpired   = "expired"
	ApprovalCancelled = "cancelled"
)

// 告警行状态（bq_alert.status）：received（占坑待接待）→ creating（认领在途，会话
// 未建成）→ session_created（已接待）/ merged（风暴合并进既有会话）。resolveLoser
// 的 CAS 认领以 received 为守卫——新增状态时 Where 条件须同步（勿绕过常量写字面量）。
const (
	AlertReceived       = "received"
	AlertCreating       = "creating"
	AlertSessionCreated = "session_created"
	AlertMerged         = "merged"
)

// 自动化 run 状态（bq_automation_run.status）。run_pending=已登记待建会话（登记与
// 建会话间的窗口态）；created=会话已建成（唯一终态前进值）；skipped_overlap/failed_enqueue
// =本拍跳过/入队失败的落账终态。
const (
	AutomationRunPending        = "run_pending"
	AutomationRunCreated        = "created"
	AutomationRunSkippedOverlap = "skipped_overlap"
	AutomationRunFailedEnqueue  = "failed_enqueue"
)

// 机器身份会话 creator 前缀（告警 webhook / 定时自动化派发）。机器身份不参与
// 审批分离钳制——其代批语义由 DecideSystem 设计承担（session_svc 钳制注释）。
const (
	CreatorAlerts     = "alerts:"
	CreatorAutomation = "automation:"
)

// IsMachineCreator 机器身份会话（alerts:webhook / automation:<id>）。
func IsMachineCreator(creator string) bool {
	return strings.HasPrefix(creator, CreatorAlerts) || strings.HasPrefix(creator, CreatorAutomation)
}
