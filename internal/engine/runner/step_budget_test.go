package runner

import (
	"errors"
	"testing"

	"github.com/oagentkit/agent/agentrun"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// TestStepCallBudget 环节预算：cap=2×max_iterations，跨重试累计，耗尽即止。
func TestStepCallBudget(t *testing.T) {
	b := newStepCallBudget(11)
	if b.Cap() != 22 {
		t.Fatalf("cap=%d want 22", b.Cap())
	}
	if !b.Allow() {
		t.Fatal("初始应放行")
	}
	b.Add(11)
	b.Add(5)
	if b.Spent() != 16 || !b.Allow() {
		t.Fatalf("spent=%d allow=%v want 16/true", b.Spent(), b.Allow())
	}
	b.Add(6)
	if b.Spent() != 22 || b.Allow() {
		t.Fatalf("spent=%d allow=%v want 22/false", b.Spent(), b.Allow())
	}
	// 非正 rounds 不累计；max_iterations<=0 兜底 1 → cap 2
	b2 := newStepCallBudget(0)
	b2.Add(0)
	b2.Add(-3)
	if b2.Cap() != 2 || b2.Spent() != 0 {
		t.Fatalf("兜底/负值处理: cap=%d spent=%d", b2.Cap(), b2.Spent())
	}
}

// TestProtocolRetryNoRerunOnBudgetExhausted 迭代预算耗尽不整体重跑：同 def/同
// max_iterations 的重跑注定同样耗尽（实弹：三层重试叠加 35 轮/80 万 token）。
func TestProtocolRetryNoRerunOnBudgetExhausted(t *testing.T) {
	r := &Runner{}
	def := &agents.AgentDef{Slug: "specialists/security-assistant", MaxIterations: 11}
	calls := 0
	run := func(string) (string, error) {
		calls++
		return "", agentrun.ErrIterationBudgetExhausted
	}
	_, err := r.runWithProtocolRetry(&agentrun.SideEffectTracker{}, def, run,
		"q", RunRequest{}, nil)
	if err == nil {
		t.Fatal("预算耗尽应返回错误")
	}
	if !errors.Is(err, agentrun.ErrIterationBudgetExhausted) {
		t.Fatalf("错误链应保留预算哨兵: %v", err)
	}
	if calls != 1 {
		t.Fatalf("预算耗尽不得整体重跑: calls=%d want 1", calls)
	}
	// 对照：非预算类运行失败仍走一次重试（既有语义不回归）。
	calls2 := 0
	run2 := func(string) (string, error) {
		calls2++
		return "", errors.New("plain failure")
	}
	_, _ = r.runWithProtocolRetry(&agentrun.SideEffectTracker{}, def, run2,
		"q", RunRequest{}, nil)
	if calls2 < 2 {
		t.Fatalf("普通失败应保留协议级重试: calls=%d want ≥2", calls2)
	}
}
