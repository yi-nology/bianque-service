// sse_limit_test.go — SSE 连接上限语义与并发压测（批三百零三，挂账余项：sseAcquire/
// sseRelease 8/身份+512 总量此前零测试覆盖）。包级 sseConn 全局态——用例间显式清零
// （anonlimit_test.go「改全局+还原」范式）；全仓无 t.Parallel 先例不并行（全局态互踩）；
// perIdentity map 键永不删除（释放只减计数），断言押计数值不押 map 长度。
package bianque

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
)

func resetSSE() {
	sseConn.Lock()
	defer sseConn.Unlock()
	sseConn.perIdentity = map[string]int{}
	sseConn.total = 0
}

func sseCounters() (total int, perIdentity map[string]int) {
	sseConn.Lock()
	defer sseConn.Unlock()
	perIdentity = make(map[string]int, len(sseConn.perIdentity))
	for k, v := range sseConn.perIdentity {
		perIdentity[k] = v
	}
	return sseConn.total, perIdentity
}

// 上限语义：每身份 8 条封顶（第 9 拒），他身份不受连带；总量 512 封顶；释放后可再取。
func TestSSEAcquireLimits(t *testing.T) {
	resetSSE()
	defer resetSSE()

	for i := 0; i < ssePerIdentityLimit; i++ {
		if !sseAcquire("a") {
			t.Fatalf("第 %d 条应放行", i+1)
		}
	}
	if sseAcquire("a") {
		t.Fatalf("第 %d 条应拒绝（每身份上限 %d）", ssePerIdentityLimit+1, ssePerIdentityLimit)
	}
	if !sseAcquire("b") {
		t.Fatal("他身份不应受连带")
	}

	// 释放一条即复活一条（配额不漂移）
	sseRelease("a")
	if !sseAcquire("a") {
		t.Fatal("释放后应可再取")
	}

	// 总量封顶：多身份铺满 512（单一身份会先撞每身份 8 上限——自坑实录）后新身份也拒
	resetSSE()
	for i := 0; i < sseTotalLimit; i++ {
		if !sseAcquire(fmt.Sprintf("bulk%d", i/ssePerIdentityLimit)) {
			t.Fatalf("总量未满应放行（第 %d 条）", i+1)
		}
	}
	if sseAcquire("newbie") {
		t.Fatalf("总量 %d 封顶后应拒绝", sseTotalLimit)
	}
}

// 配对不变量：未取先放不下溢；超额释放只减到 0（total 恒非负）。
func TestSSEReleasePairing(t *testing.T) {
	resetSSE()
	defer resetSSE()

	sseRelease("ghost")
	if total, _ := sseCounters(); total != 0 {
		t.Fatalf("未取先放不得下溢: total=%d", total)
	}
	sseAcquire("x")
	sseRelease("x")
	sseRelease("x")
	sseRelease("x")
	if total, per := sseCounters(); total != 0 || per["x"] != 0 {
		t.Fatalf("超额释放只减到 0: total=%d per=%v", total, per)
	}
}

// 并发压测（make race 下验证无数据竞争）：100 goroutine × 混合 acquire/release，
// 少数身份轧压上限；结束后计数全零、成功数与释放数恒等。
func TestSSEConcurrentAcquireRelease(t *testing.T) {
	resetSSE()
	defer resetSSE()

	const goroutines = 100
	const rounds = 50
	var acquired atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := []string{"u1", "u2", "u3", "u4", "u5"}[i%5]
			for j := 0; j < rounds; j++ {
				if sseAcquire(id) {
					acquired.Add(1)
					sseRelease(id)
				}
			}
		}(i)
	}
	wg.Wait()

	total, per := sseCounters()
	if total != 0 {
		t.Fatalf("全配对应归零: total=%d", total)
	}
	for id, n := range per {
		if n != 0 {
			t.Fatalf("身份 %s 计数未归零: %d", id, n)
		}
	}
	if acquired.Load() == 0 {
		t.Fatal("并发窗内应有成功配额（上限语义未被并发放穿也没被误拒到零）")
	}
}
