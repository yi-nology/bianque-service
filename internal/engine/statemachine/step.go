// Package statemachine 环节状态机（PHASE1_PLAN §6.2）：合法转移表硬编码 + 全覆盖单测。
// 所有状态迁移走条件 UPDATE（repo 层），影响行数=0 即竞态失败——standalone/cluster 同一写法。
package statemachine

import "fmt"

// StepStatus 环节状态。
type StepStatus string

const (
	StatusCreated         StepStatus = "created"
	StatusRunning         StepStatus = "running"
	StatusWaitingApproval StepStatus = "waiting_approval"
	StatusApproved        StepStatus = "approved"
	StatusRejected        StepStatus = "rejected"
	StatusExpired         StepStatus = "expired"
	StatusSucceeded       StepStatus = "succeeded"
	StatusFailed          StepStatus = "failed"
	StatusRolledBack      StepStatus = "rolled_back"
	StatusSkipped         StepStatus = "skipped"
	StatusCancelled       StepStatus = "cancelled"
)

// StepType 环节类别；plan/execute 必经审批态，readonly 裁剪审批（AGENTS 治理闸门）。
type StepType string

const (
	TypeReadonly StepType = "readonly"
	TypePlan     StepType = "plan"
	TypeApproval StepType = "approval"
	TypeExecute  StepType = "execute"
	TypeVerify   StepType = "verify"
)

// transitions 合法转移表。
var transitions = map[StepStatus][]StepStatus{
	StatusCreated:         {StatusRunning, StatusSkipped},
	StatusRunning:         {StatusSucceeded, StatusFailed, StatusWaitingApproval},
	StatusWaitingApproval: {StatusApproved, StatusRejected, StatusExpired, StatusCancelled},
	StatusApproved:        {StatusRunning},
	StatusFailed:          {StatusRolledBack},
	// rejected/expired/succeeded/skipped/rolled_back/cancelled 为终态
}

// CanTransition 判定 from→to 是否合法。
func CanTransition(from, to StepStatus) bool {
	for _, next := range transitions[from] {
		if next == to {
			return true
		}
	}
	return false
}

// MustTransition 非法转移返回错误（repo 条件 UPDATE 前的快速失败；DB 侧仍有条件守卫兜底）。
func MustTransition(from, to StepStatus) error {
	if CanTransition(from, to) {
		return nil
	}
	return fmt.Errorf("非法状态转移: %s → %s", from, to)
}

// RequiresApproval 该环节类别是否必须经过审批态。
func RequiresApproval(t StepType) bool {
	return t == TypePlan || t == TypeExecute
}

// IsTerminal 是否终态。
func IsTerminal(s StepStatus) bool {
	return s == StatusRejected || s == StatusExpired || s == StatusSucceeded ||
		s == StatusSkipped || s == StatusRolledBack || s == StatusCancelled
}
