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
		{SessionWaitingApproval, SessionTimedOut},  // 会话超时兜底收敛
		{SessionWaitingApproval, SessionSucceeded}, // 滞留等待态的终态收敛（批次五百四十四）
		{SessionWaitingApproval, SessionFailed},    // 同上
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
		{SessionSucceeded, SessionFailed},  // 终态互转
		{SessionSucceeded, SessionRunning}, // 终态必须经 created 重开
		{SessionTimedOut, SessionCreated},  // 超时产出存疑，须人工显性复核（Cancel→续跑路径）
		{SessionTimedOut, SessionRunning},  // 同上
		{SessionFailed, SessionRunning},    // 同上
		{SessionCreated, SessionSucceeded}, // 未编排不可落成功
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

// 终态/可续跑谓词真值表（2026-10-04 谓词单源收口的直接锁：新增会话状态漏登记=此处红）。
func TestIsSessionTerminal(t *testing.T) {
	cases := map[string]bool{
		SessionSucceeded:       true,
		SessionFailed:          true,
		SessionCancelled:       true,
		SessionTimedOut:        true,
		SessionCreated:         false,
		SessionRunning:         false,
		SessionWaitingApproval: false,
		"":                     false,
		"degraded":             false, // 未登记的新值按非终态（deny by default）
	}
	for status, want := range cases {
		if got := IsSessionTerminal(status); got != want {
			t.Errorf("IsSessionTerminal(%q) = %v, want %v", status, got, want)
		}
	}
}

func TestIsSessionReopenable(t *testing.T) {
	cases := map[string]bool{
		SessionSucceeded:       true,
		SessionFailed:          true,
		SessionCancelled:       true,
		SessionTimedOut:        false, // 超时产出存疑须人工显性复核（上方非法边同款论证）
		SessionCreated:         false,
		SessionRunning:         false,
		SessionWaitingApproval: false,
	}
	for status, want := range cases {
		if got := IsSessionReopenable(status); got != want {
			t.Errorf("IsSessionReopenable(%q) = %v, want %v", status, got, want)
		}
	}
	// 不变式：可续跑集=终态集剔除 timed_out（两词表今后同增同改）。
	if len(SessionReopenableStatuses) != len(SessionTerminalStatuses)-1 {
		t.Errorf("可续跑集应=终态集-1（timed_out）：reopenable=%d terminal=%d",
			len(SessionReopenableStatuses), len(SessionTerminalStatuses))
	}
}
