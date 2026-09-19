// status.go — 会话/审批状态与机器身份 creator 的单一常量源（批次二十七收敛）。
// 值即 DB 列与事件载荷的历史字面量，只增不改。环节（step）状态不在此定义：
// engine/statemachine.StepStatus 已是类型化单源；repo.TransitionStep 暂以裸字面量
// 调用属已知缺口（批次二十七 spec §1-D）。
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
