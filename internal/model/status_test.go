package model

// 会话状态迁移白名单回归（状态机显式化）：核心合法边放行、危险边拒绝。

import "testing"

func TestCanTransitionSession(t *testing.T) {
	legal := [][2]string{
		{SessionCreated, SessionRunning},
		{SessionCreated, SessionCancelled},
		{SessionRunning, SessionCreated},         // 续跑/接管回 created
		{SessionRunning, SessionWaitingApproval}, // 提审
		{SessionWaitingApproval, SessionRunning}, // 批准恢复
		{SessionWaitingApproval, SessionCancelled},
		{SessionWaitingApproval, SessionTimedOut}, // 会话超时兜底收敛
		{SessionRunning, SessionSucceeded},
		{SessionRunning, SessionFailed},
		{SessionRunning, SessionCancelled},
		{SessionRunning, SessionTimedOut},
		{SessionSucceeded, SessionCreated}, // 终态续跑
		{SessionFailed, SessionCreated},
		{SessionCancelled, SessionCreated},
	}
	for _, e := range legal {
		if !CanTransitionSession(e[0], e[1]) {
			t.Errorf("%s→%s 应合法", e[0], e[1])
		}
	}
	illegal := [][2]string{
		{SessionSucceeded, SessionFailed},   // 终态互转
		{SessionSucceeded, SessionRunning},  // 终态必须经 created 重开
		{SessionTimedOut, SessionCreated},   // 超时产出存疑，须人工显性复核（Cancel→续跑路径）
		{SessionTimedOut, SessionRunning},   // 同上
		{SessionFailed, SessionRunning},     // 同上
		{SessionCreated, SessionSucceeded},  // 未编排不可落成功
		{SessionWaitingApproval, SessionCreated},
		{SessionCancelled, SessionSucceeded},
	}
	for _, e := range illegal {
		if CanTransitionSession(e[0], e[1]) {
			t.Errorf("%s→%s 应拒绝", e[0], e[1])
		}
	}
	// from 空 = 不限前置（恢复循环强收敛保留语义）。
	if !CanTransitionSession("", SessionFailed) {
		t.Error("空 from 应放行（恢复循环强收敛语义）")
	}
}
