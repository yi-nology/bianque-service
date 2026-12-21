package inventory

import (
	"context"
	"testing"
	"time"
)

// WaitWarmup 闸（2026-12-21）：预热未启动（nil 通道）立返；预热在跑时等到 close；
// ctx 截止也放行（尽力而为不拖死启动）。
func TestWaitWarmupGate(t *testing.T) {
	s := &InventorySvc{}
	// 未启动：立返
	done := make(chan struct{})
	go func() { s.WaitWarmup(context.Background()); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("未启动预热时 WaitWarmup 应立返")
	}

	// 预热在跑（模拟）：WaitWarmup 等 close 才返
	ch := make(chan struct{})
	s.warmupMu.Lock()
	s.warmupDone = ch
	s.warmupMu.Unlock()
	released := make(chan struct{})
	go func() { s.WaitWarmup(context.Background()); close(released) }()
	select {
	case <-released:
		t.Fatal("预热未完成时 WaitWarmup 不应返回")
	case <-time.After(80 * time.Millisecond):
	}
	close(ch)
	select {
	case <-released:
	case <-time.After(time.Second):
		t.Fatal("预热 close 后 WaitWarmup 应返回")
	}

	// ctx 截止：有界放行
	ch2 := make(chan struct{})
	s.warmupMu.Lock()
	s.warmupDone = ch2
	s.warmupMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	s.WaitWarmup(ctx)
	if time.Since(start) > time.Second {
		t.Fatal("ctx 截止后应很快返回")
	}
}
