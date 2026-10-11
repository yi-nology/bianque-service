package scheduler

// 轮次排水单测（批次二百九十四，差距审计 P0-2）：DrainTurns 等待语义（无在途秒回/
// 有在途等收敛/预算耗尽强制收刀）与 detachTurnCtx 门控。

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestDrainTurnsWaitsForActiveTurns(t *testing.T) {
	s := New(Deps{DrainTimeout: 5 * time.Second})
	_, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	unpin := s.trackCancel("s1", cancel)
	defer unpin()

	done := make(chan error, 1)
	go func() { done <- s.DrainTurns(context.Background()) }()

	// 在途轮存在：排水不应立即返回。
	select {
	case <-done:
		t.Fatal("在途轮存在时 DrainTurns 不应立即返回")
	case <-time.After(400 * time.Millisecond):
	}
	unpin() // 轮自然收敛（registry 清空）
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("排水应恒 nil: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("registry 清空后排水应返回")
	}
}

func TestDrainTurnsDeadlineCancelsLeftovers(t *testing.T) {
	s := New(Deps{DrainTimeout: time.Hour})
	turnCtx, turnCancel := context.WithCancelCause(context.Background())
	defer turnCancel(nil)
	unpin := s.trackCancel("s1", turnCancel)
	defer unpin()

	// closer 预算 200ms：在途轮不收敛 → 强制收刀（turn ctx 被以 ErrDrainDeadline 取消）。
	dctx, dcancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer dcancel()
	if err := s.DrainTurns(dctx); err != nil {
		t.Fatalf("排水应恒 nil: %v", err)
	}
	if turnCtx.Err() == nil {
		t.Fatal("预算耗尽应强制取消在途轮")
	}
	if !errors.Is(context.Cause(turnCtx), ErrDrainDeadline) {
		t.Fatalf("取消原因应为 ErrDrainDeadline: %v", context.Cause(turnCtx))
	}
}

func TestDrainTurnsDisabledAndEmpty(t *testing.T) {
	// 负=排水关闭：立即返回且不动 registry。
	s := New(Deps{DrainTimeout: -time.Second})
	if err := s.DrainTurns(context.Background()); err != nil {
		t.Fatal(err)
	}
	// 空 registry：立即返回。
	s2 := New(Deps{})
	if err := s2.DrainTurns(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestDetachTurnCtxGate(t *testing.T) {
	s := New(Deps{DrainTimeout: time.Minute})
	root, cancelRoot := context.WithCancel(context.Background())
	detached := s.detachTurnCtx(root)
	cancelRoot()
	if detached.Err() != nil {
		t.Fatal("脱钩后根 ctx 取消不应传播")
	}
	// 负=关闭脱钩（存量语义：根 ctx 取消即杀轮）。
	sOff := New(Deps{DrainTimeout: -time.Second})
	root2, cancelRoot2 := context.WithCancel(context.Background())
	kept := sOff.detachTurnCtx(root2)
	cancelRoot2()
	if kept.Err() == nil {
		t.Fatal("脱钩关闭态应保留取消传播")
	}
}
