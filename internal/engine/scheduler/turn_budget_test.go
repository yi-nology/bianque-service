package scheduler

// 单轮 token 预算（scheduler.turn_token_budget）单测：计数/达线一次/failed 取消原因/
// 零预算零行为/续跑轮归零。取消验证走真实 CancelCause 渠道（TrackCancel 注册句柄），
// 不 mock——这条链的契约就是 ctx.Cause，mock 掉就只剩「函数被调用过」。

import (
	"context"
	"errors"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

func TestChargeTurnTokensCancelsOnce(t *testing.T) {
	s := &Scheduler{}
	s.Swap(Deps{TurnTokenBudget: 100})
	ctx, cancel := context.WithCancelCause(context.Background())
	defer s.recovery().TrackCancel("s1", cancel)()
	s.resetTurnBudget("s1")

	s.chargeTurnTokens("s1", 40)
	if ctx.Err() != nil {
		t.Fatalf("未达预算就取消了: %v", context.Cause(ctx))
	}
	s.chargeTurnTokens("s1", 70) // 累计 110 ≥ 100
	<-ctx.Done()
	if !errors.Is(context.Cause(ctx), contract.ErrTurnTokenBudget) {
		t.Fatalf("取消原因应为 ErrTurnTokenBudget，实得: %v", context.Cause(ctx))
	}

	// 达线后迟到回调：不重复取消、不覆盖原始原因（这里原因本来就相同，验的是不 panic）。
	s.chargeTurnTokens("s1", 1000)
	if !errors.Is(context.Cause(ctx), contract.ErrTurnTokenBudget) {
		t.Fatalf("迟到回调不应改变取消原因，实得: %v", context.Cause(ctx))
	}
}

func TestChargeTurnTokensZeroBudgetNoop(t *testing.T) {
	s := &Scheduler{}
	s.Swap(Deps{TurnTokenBudget: 0})
	ctx, cancel := context.WithCancelCause(context.Background())
	defer s.recovery().TrackCancel("s2", cancel)()
	s.resetTurnBudget("s2")

	s.chargeTurnTokens("s2", 10_000_000)
	if ctx.Err() != nil {
		t.Fatalf("预算 0=不限，不得取消: %v", context.Cause(ctx))
	}
	if got := s.turnBudget().snapshot("s2"); got != 0 {
		t.Fatalf("预算关闭时不应累计（省一次 map 写），实得 %d", got)
	}
}

func TestChargeTurnTokensResetsPerTurn(t *testing.T) {
	s := &Scheduler{}
	s.Swap(Deps{TurnTokenBudget: 100})
	ctx, cancel := context.WithCancelCause(context.Background())
	defer s.recovery().TrackCancel("s3", cancel)()
	s.resetTurnBudget("s3")

	s.chargeTurnTokens("s3", 60)
	// 新一轮（排队续跑/中断续跑）必须从零算：60+60 若跨轮累计会误杀第二轮。
	s.resetTurnBudget("s3")
	s.chargeTurnTokens("s3", 60)
	if ctx.Err() != nil {
		t.Fatalf("续跑轮应重新计数（60<100），不得取消: %v", context.Cause(ctx))
	}
	if got := s.turnBudget().snapshot("s3"); got != 60 {
		t.Fatalf("续跑轮计数应为 60，实得 %d", got)
	}
	s.chargeTurnTokens("s3", 50) // 110 ≥ 100
	<-ctx.Done()
	if !errors.Is(context.Cause(ctx), contract.ErrTurnTokenBudget) {
		t.Fatalf("第二轮达线应取消，实得: %v", context.Cause(ctx))
	}
}

func TestTurnBudgetIgnoresLateCallbacks(t *testing.T) {
	b := newTurnBudget()
	// 未 reset（轮未开始/已 clear）：迟到回调不得建条目、不得触发取消。
	if _, fire := b.add("late", 1_000_000, 100); fire {
		t.Fatal("轮外回调不得触发预算取消")
	}
	if got := b.snapshot("late"); got != 0 {
		t.Fatalf("轮外回调不得建条目，实得 %d", got)
	}
}

func TestTurnBudgetClearReleasesEntries(t *testing.T) {
	b := newTurnBudget()
	b.reset("x")
	b.add("x", 10, 100)
	if got := b.snapshot("x"); got != 10 {
		t.Fatalf("累计应为 10，实得 %d", got)
	}
	b.clear("x")
	if got := b.snapshot("x"); got != 0 {
		t.Fatalf("clear 后应归零，实得 %d", got)
	}
}
