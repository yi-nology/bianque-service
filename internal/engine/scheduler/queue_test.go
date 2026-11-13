package scheduler

// 续跑预算闸与目标续跑解析的纯函数面回归（P1-4/P3-2）。

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func budgetSched(max int, tokenBudget int64) *Scheduler {
	return New(contract.Deps{MaxAutoContinues: max, SessionTokenBudget: tokenBudget})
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
