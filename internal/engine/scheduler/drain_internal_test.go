package scheduler

// 排水**宿主集成**单测：Scheduler 满足 drain.Turns（轮注册表计数 / 批量取消），
// 且 detachTurnCtx 门控按 contract.Deps.DrainTimeout 生效。
//
// 分工（抽取后的口径）：
//   - **机制语义**（等待/强制收刀/关闭态/值保留）→ harness/drain 的单测，用假 Turns 钉住；
//   - **本文件**只验适配：Scheduler 的轮注册表接到 drain.Turns 上是否正确
//     （注册即在途、unpin 即收敛、超时以 ErrDrainDeadline 取消轮 ctx）。
//
// 原批次二百九十四测试同覆盖；此处随 drain 下沉 harness 后重写为集成视角。

import (
	"context"
	"errors"
	"testing"
	"time"

	hdrain "github.com/yi-nology/agent-harness/drain"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

func TestSchedulerSatisfiesDrainTurns(t *testing.T) {
	var _ hdrain.Turns = turnRegistry{} // 编译期断言：适配面完整
}

func TestDrainWaitsForTrackedTurn(t *testing.T) {
	s := New(contract.Deps{DrainTimeout: 5 * time.Second})
	_, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	unpin := s.recovery().TrackCancel("s1", cancel)
	defer unpin()

	done := make(chan error, 1)
	go func() { done <- s.DrainTurns(context.Background()) }()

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

func TestDrainDeadlineCancelsTrackedTurn(t *testing.T) {
	s := New(contract.Deps{DrainTimeout: time.Hour})
	turnCtx, turnCancel := context.WithCancelCause(context.Background())
	defer turnCancel(nil)
	unpin := s.recovery().TrackCancel("s1", turnCancel)
	defer unpin()

	dctx, dcancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer dcancel()
	if err := s.DrainTurns(dctx); err != nil {
		t.Fatalf("排水应恒 nil: %v", err)
	}
	if turnCtx.Err() == nil {
		t.Fatal("预算耗尽应强制取消在途轮")
	}
	if !errors.Is(context.Cause(turnCtx), hdrain.ErrDeadline) {
		t.Fatalf("取消原因应为 ErrDeadline: %v", context.Cause(turnCtx))
	}
}

func TestDrainDisabledAndEmpty(t *testing.T) {
	// 负=排水关闭：立即返回且不动 registry。
	s := New(contract.Deps{DrainTimeout: -time.Second})
	_, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	unpin := s.recovery().TrackCancel("s1", cancel)
	defer unpin()
	if err := s.DrainTurns(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.recovery().ActiveTurns() != 1 {
		t.Fatal("关闭态不应触碰轮注册表")
	}
	// 空 registry：立即返回。
	s2 := New(contract.Deps{})
	if err := s2.DrainTurns(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestDetachTurnCtxGate(t *testing.T) {
	s := New(contract.Deps{DrainTimeout: time.Minute})
	root, cancelRoot := context.WithCancel(context.Background())
	detached := s.detachTurnCtx(root)
	cancelRoot()
	if detached.Err() != nil {
		t.Fatal("脱钩后根 ctx 取消不应传播")
	}
	// 负=关闭脱钩（存量语义：根 ctx 取消即杀轮）。
	sOff := New(contract.Deps{DrainTimeout: -time.Second})
	root2, cancelRoot2 := context.WithCancel(context.Background())
	kept := sOff.detachTurnCtx(root2)
	cancelRoot2()
	if kept.Err() == nil {
		t.Fatal("脱钩关闭态应保留取消传播")
	}
}
