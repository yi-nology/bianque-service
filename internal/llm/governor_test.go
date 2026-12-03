package llm

// KeyedGate 单测（批次四十四）：限在飞/按键隔离/ctx 排队取消。
//
// GovernorModel 装饰器本体已收编 oagentkit/llm/wrap（llm#198，批次五百六十九），
// 在飞封顶与派生共享契约由上游契约测试覆盖（governor_test.go 上游仓）。

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestKeyedGateCap(t *testing.T) {
	g := NewKeyedGate(2)
	var inFlight, maxInFlight atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release, err := g.Acquire(context.Background(), "m1")
			if err != nil {
				t.Errorf("Acquire: %v", err)
				return
			}
			n := inFlight.Add(1)
			for {
				old := maxInFlight.Load()
				if n <= old || maxInFlight.CompareAndSwap(old, n) {
					break
				}
			}
			time.Sleep(10 * time.Millisecond)
			inFlight.Add(-1)
			release()
		}()
	}
	wg.Wait()
	if maxInFlight.Load() > 2 {
		t.Fatalf("在飞数超上限: %d", maxInFlight.Load())
	}
}

func TestKeyedGatePerKeyIsolation(t *testing.T) {
	g := NewKeyedGate(1)
	r1, err := g.Acquire(context.Background(), "m1")
	if err != nil {
		t.Fatal(err)
	}
	defer r1()
	// 不同键互不影响（m2 与 m1 各自独立名额）
	r2, err := g.Acquire(context.Background(), "m2")
	if err != nil {
		t.Fatal(err)
	}
	r2()
}

func TestKeyedGateCtxCancelWhileQueued(t *testing.T) {
	g := NewKeyedGate(1)
	r1, err := g.Acquire(context.Background(), "k")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err = g.Acquire(ctx, "k"); err == nil {
		r1()
		t.Fatal("排队中被取消应返回 ctx.Err()")
	}
	r1()
	// 取消者不占名额：随后可正常获取
	if r2, err := g.Acquire(context.Background(), "k"); err != nil {
		t.Fatalf("取消后应可获取: %v", err)
	} else {
		r2()
	}
}

func TestUnlimitedGatePassThrough(t *testing.T) {
	g := NewKeyedGate(0)
	for i := 0; i < 100; i++ {
		r, err := g.Acquire(context.Background(), "k")
		if err != nil {
			t.Fatal(err)
		}
		r()
	}
}
