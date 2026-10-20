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

func TestExtractNextAction(t *testing.T) {
	if got := extractNextAction("目标未达成。\n下一步建议：补充内存证据后复核"); got != "补充内存证据后复核" {
		t.Fatalf("应取标记后整行, got %q", got)
	}
	if got := extractNextAction("目标已达成"); got != "" {
		t.Fatalf("无标记应返回空, got %q", got)
	}
	if got := extractNextAction("下一步建议：" + strings.Repeat("长", 600)); len([]rune(got)) > 513 { // TruncEllipsis 按字符截 512+省略号
		t.Fatalf("应按 512 字符截断, got %d", len([]rune(got)))
	}
}

func TestGoalVerifyInstructionSniffMarker(t *testing.T) {
	// 【目标核验】是 mock 分派嗅探标记（llm/mock.go），字面不得漂移。
	if !strings.Contains(goalVerifyInstruction("目标", "报告"), "【目标核验】") {
		t.Fatal("核验指令缺嗅探标记")
	}
	if !strings.Contains(goalVerifyInstruction("目标", "报告"), goalNextActionMarker) {
		t.Fatal("核验指令缺下一步标记说明")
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
