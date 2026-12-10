package scheduler

// 单轮 token 预算（scheduler.turn_token_budget）单测：计数/达线一次/failed 取消原因/
// 零预算零行为/续跑轮归零。取消验证走真实 CancelCause 渠道（TrackCancel 注册句柄），
// 不 mock——这条链的契约就是 ctx.Cause，mock 掉就只剩「函数被调用过」。

import (
	"context"
	"errors"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestChargeTurnTokensCancelsOnce(t *testing.T) {
	s := &Scheduler{}
	s.Swap(Deps{TurnTokenBudget: 100})
	ctx, cancel := context.WithCancelCause(context.Background())
	defer s.recovery().TrackCancel("s1", cancel)()
	s.resetTurnBudget(&model.Session{SessionID: "s1"})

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
	s.resetTurnBudget(&model.Session{SessionID: "s2"})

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
	s.resetTurnBudget(&model.Session{SessionID: "s3"})

	s.chargeTurnTokens("s3", 60)
	// 新一轮（排队续跑/中断续跑）必须从零算：60+60 若跨轮累计会误杀第二轮。
	s.resetTurnBudget(&model.Session{SessionID: "s3"})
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
	b.reset("x", 100)
	b.add("x", 10, 100)
	if got := b.snapshot("x"); got != 10 {
		t.Fatalf("累计应为 10，实得 %d", got)
	}
	b.clear("x")
	if got := b.snapshot("x"); got != 0 {
		t.Fatalf("clear 后应归零，实得 %d", got)
	}
}

// 按链覆盖（scheduler.turn_token_budget_by_chain，2026-12-10 M2 立项）：会话钉扎的
// 链命中覆盖 ⇒ 用链预算；未命中 ⇒ 回落全局。覆盖只影响该会话，不污染其他会话。
func TestTurnBudgetPerChainOverride(t *testing.T) {
	s := &Scheduler{}
	s.Swap(Deps{
		TurnTokenBudget:        100,
		TurnTokenBudgetByChain: map[string]int64{"workflow/heavy-audit": 300},
	})
	ctx, cancel := context.WithCancelCause(context.Background())
	defer s.recovery().TrackCancel("c1", cancel)()
	s.resetTurnBudget(&model.Session{SessionID: "c1", PinnedExpert: "workflow/heavy-audit"})

	s.chargeTurnTokens("c1", 250) // 250 < 300：链预算下不得取消
	if ctx.Err() != nil {
		t.Fatalf("链预算 300 下 250 就取消了: %v", context.Cause(ctx))
	}
	s.chargeTurnTokens("c1", 60) // 310 ≥ 300
	<-ctx.Done()
	if !errors.Is(context.Cause(ctx), contract.ErrTurnTokenBudget) {
		t.Fatalf("取消原因应为 ErrTurnTokenBudget，实得: %v", context.Cause(ctx))
	}
}

func TestTurnBudgetPerChainFallback(t *testing.T) {
	s := &Scheduler{}
	s.Swap(Deps{
		TurnTokenBudget: 100,
		TurnTokenBudgetByChain: map[string]int64{
			"workflow/heavy-audit": 300,
			"workflow/disabled":    -1, // 非正值=该项不生效
		},
	})

	// 未命中覆盖的链：走全局 100。
	ctxA, cancelA := context.WithCancelCause(context.Background())
	defer s.recovery().TrackCancel("f1", cancelA)()
	s.resetTurnBudget(&model.Session{SessionID: "f1", PinnedExpert: "workflow/other"})
	s.chargeTurnTokens("f1", 110)
	<-ctxA.Done()

	// 覆盖值为非正：回落全局 100。
	ctxB, cancelB := context.WithCancelCause(context.Background())
	defer s.recovery().TrackCancel("f2", cancelB)()
	s.resetTurnBudget(&model.Session{SessionID: "f2", PinnedExpert: "workflow/disabled"})
	s.chargeTurnTokens("f2", 110)
	<-ctxB.Done()

	// nil 会话：reset 静默返回，不留下任何条目。
	s.resetTurnBudget(nil)
	if got := s.turnBudget().snapshot(""); got != 0 {
		t.Fatalf("nil 会话不得建条目，实得 %d", got)
	}
}

// 阈值在轮开始时固化：轮内配置热更（Swap Deps）不改本轮判定口径——否则同一轮
// 前后段预算不同，取消边界不可复现。
func TestTurnBudgetThresholdFixedAtRoundStart(t *testing.T) {
	s := &Scheduler{}
	s.Swap(Deps{TurnTokenBudget: 100})
	ctx, cancel := context.WithCancelCause(context.Background())
	defer s.recovery().TrackCancel("r1", cancel)()
	s.resetTurnBudget(&model.Session{SessionID: "r1"})

	s.Swap(Deps{TurnTokenBudget: 1000}) // 轮内热更：不应放行本轮
	s.chargeTurnTokens("r1", 150)
	<-ctx.Done()
	if !errors.Is(context.Cause(ctx), contract.ErrTurnTokenBudget) {
		t.Fatalf("本轮阈值应固化为 100（150 应触发取消），实得: %v", context.Cause(ctx))
	}
}
