package scheduler

// 续跑预算闸与目标续跑解析的纯函数面回归（P1-4/P3-2）。

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func budgetSched(max int, tokenBudget int64) *Scheduler {
	return New(Deps{MaxAutoContinues: max, SessionTokenBudget: tokenBudget})
}

func TestBudgetStateSemantics(t *testing.T) {
	zero := &model.Session{}
	if reason, ok := budgetSched(0, 0).queue().BudgetState(zero); !ok || reason != "" {
		t.Fatalf("Max=0 应为不限（零值=存量行为）, got ok=%v reason=%s", ok, reason)
	}
	if _, ok := budgetSched(-1, 0).queue().BudgetState(zero); ok {
		t.Fatal("Max<0 应禁用自动续跑")
	}
	if _, ok := budgetSched(3, 0).queue().BudgetState(&model.Session{AutoContinues: 3}); ok {
		t.Fatal("达上限应拒绝续跑")
	}
	if _, ok := budgetSched(3, 0).queue().BudgetState(&model.Session{AutoContinues: 2}); !ok {
		t.Fatal("未达限应放行")
	}
	if reason, ok := budgetSched(0, 100).queue().BudgetState(&model.Session{PromptTokens: 60, CompletionTokens: 40}); ok || reason != "token_budget_exhausted" {
		t.Fatalf("token 预算尽应拒绝, got ok=%v reason=%s", ok, reason)
	}
	if _, ok := budgetSched(0, 100).queue().BudgetState(&model.Session{PromptTokens: 60, CompletionTokens: 39}); !ok {
		t.Fatal("token 未达预算应放行")
	}
}

func TestInterruptedCauseTextAndReport(t *testing.T) {
	if got := interruptedCauseTextCause(ErrUserCancelled); got != "用户取消" {
		t.Fatalf("用户取消文案错: %q", got)
	}
	if got := interruptedCauseTextCause(ErrSteered); got != "用户接管" {
		t.Fatalf("接管文案错: %q", got)
	}
	rep := interruptedReport("specialists/memory-analysis", "用户取消")
	if !strings.Contains(rep.Conclusion, "被中断（用户取消）") {
		t.Fatalf("占位报告应写明中断原因: %q", rep.Conclusion)
	}
	if rep.Confidence != "low" {
		t.Fatalf("中断占位应为低置信: %q", rep.Confidence)
	}
}
