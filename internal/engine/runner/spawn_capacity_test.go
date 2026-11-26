package runner

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/yi-nology/goagent-kernel/scheduling"
)

// TestSpawnCapacityAdmitsUpToLimit 容量闸：不超过上限的申请全部放行。
func TestSpawnCapacityAdmitsUpToLimit(t *testing.T) {
	s := &spawnCapacityState{limit: 3}
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if _, ok := s.acquire(ctx); !ok {
			t.Fatalf("第 %d 次申请被拒（上限 3，应全部放行）", i+1)
		}
	}
	st := s.Stats()
	if st.Active != 3 {
		t.Fatalf("active=%d，期望 3", st.Active)
	}
	if st.Peak != 3 {
		t.Fatalf("peak=%d，期望 3", st.Peak)
	}
	if st.Rejected != 0 {
		t.Fatalf("rejected=%d，期望 0（未触顶不该有拒绝）", st.Rejected)
	}
}

// TestSpawnCapacityRejectsBeyondLimit 容量闸：超上限**立即拒**（准入不排队）。
func TestSpawnCapacityRejectsBeyondLimit(t *testing.T) {
	s := &spawnCapacityState{limit: 2}
	ctx := context.Background()
	_, _ = s.acquire(ctx)
	_, _ = s.acquire(ctx)
	if _, ok := s.acquire(ctx); ok {
		t.Fatal("第 3 次申请被放行（上限 2，应拒）")
	}
	st := s.Stats()
	if st.Rejected != 1 {
		t.Fatalf("rejected=%d，期望 1（拒绝必须留痕——静默丢弃最坏）", st.Rejected)
	}
	if st.Active != 2 {
		t.Fatalf("active=%d，期望 2（被拒的申请不得占用名额）", st.Active)
	}
}

// TestSpawnCapacityReleaseFreesSlot 归还名额后可再申请（闸不能变成一次性闸）。
func TestSpawnCapacityReleaseFreesSlot(t *testing.T) {
	s := &spawnCapacityState{limit: 1}
	ctx := context.Background()
	if _, ok := s.acquire(ctx); !ok {
		t.Fatal("首次申请被拒")
	}
	if _, ok := s.acquire(ctx); ok {
		t.Fatal("满员时申请被放行")
	}
	s.release()
	if _, ok := s.acquire(ctx); !ok {
		t.Fatal("归还名额后申请仍被拒（闸未释放）")
	}
}

// TestSpawnCapacityUnlimited 0=不限（兼容旧行为）：永不拒，但**仍计数**（诊断面要看得见峰值）。
func TestSpawnCapacityUnlimited(t *testing.T) {
	s := &spawnCapacityState{limit: 0}
	ctx := context.Background()
	for i := 0; i < 20; i++ {
		if _, ok := s.acquire(ctx); !ok {
			t.Fatalf("不限档第 %d 次申请被拒（limit=0 应永不拒）", i+1)
		}
	}
	st := s.Stats()
	if st.Active != 20 {
		t.Fatalf("active=%d，期望 20（不限档仍须计数）", st.Active)
	}
	if st.Rejected != 0 {
		t.Fatalf("rejected=%d，期望 0", st.Rejected)
	}
}

// TestSpawnCapacityConcurrentNoOversell 并发下**不得超卖**（CAS 循环的真正判据）。
//
// ⚠️ 这是本闸最容易写错的地方：读-判-写三步若非原子，两个并发调用都读到
// active=limit-1 ⇒ 双方都放行 ⇒ 实际并发 = limit+1（超卖）。
// 判据用**真实并发**（多 goroutine 同时抢）而不是顺序调用——顺序调用看不出竞态。
func TestSpawnCapacityConcurrentNoOversell(t *testing.T) {
	const limit = 4
	const workers = 64
	s := &spawnCapacityState{limit: limit}
	ctx := context.Background()
	var wg sync.WaitGroup
	var mu sync.Mutex
	admitted := 0
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, ok := s.acquire(ctx); ok {
				mu.Lock()
				admitted++
				mu.Unlock()
				cur := s.active.Load()
				for {
					p := s.peak.Load()
					if cur <= p || s.peak.CompareAndSwap(p, cur) {
						break
					}
				}
				// 持有一小会儿，让并发窗口真实存在
				s.release()
			}
		}()
	}
	close(start)
	wg.Wait()
	st := s.Stats()
	if st.Peak > limit {
		t.Fatalf("peak=%d > 上限 %d（并发下超卖）", st.Peak, limit)
	}
	if st.Active != 0 {
		t.Fatalf("active=%d，期望 0（全部归还）", st.Active)
	}
	if st.Rejected != int64(workers-admitted) {
		t.Fatalf("rejected=%d，期望 %d（放行 %d）", st.Rejected, workers-admitted, admitted)
	}
}

// TestSpawnCapacityDeniedErrorHasCauseAndAction 拒绝文本必须**自带成因与处置**。
//
// 判据：只说「失败」等于把判断甩给用户——「明确拒绝」的全部价值在文本里。
func TestSpawnCapacityDeniedErrorHasCauseAndAction(t *testing.T) {
	err := spawnCapacityDeniedError(8, "explore")
	msg := err.Error()
	// ⚠️ 判据钉**语义要素**（上限数字 / 档位 / 处置指引 / 容量语义），**不钉具体措辞**——
	//   措辞是实现细节，改文案不该让门禁变红（实弹：等价改写 E2 改文案即假红）。
	//   但「容量」这个语义词要保留：拒绝文本必须让读者知道是**容量**问题，
	//   否则用户无从判断「该等还是该减并发」。
	for _, want := range []string{"容量", "8", "explore", "处置"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("拒绝文本缺 %q：%s", want, msg)
		}
	}
}

// TestSpawnCapacityContextCancelledParent 已取消的父任务**不占名额**（避免给死任务占位）。
func TestSpawnCapacityContextCancelledParent(t *testing.T) {
	s := &spawnCapacityState{limit: 1}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, ok := s.acquire(ctx); ok {
		t.Fatal("已取消的 ctx 仍被放行（会给死掉的父任务占名额）")
	}
	st := s.Stats()
	if st.Active != 0 {
		t.Fatalf("active=%d，期望 0", st.Active)
	}
}

// TestRunnerSpawnCapacityDefault 缺省装配：未显式注入时上限=8（与 dsh 同款）。
func TestRunnerSpawnCapacityDefault(t *testing.T) {
	r := NewRunner(nil, nil, nil)
	st := r.SpawnCapacityStats()
	if st.Limit != spawnCapacityDefault {
		t.Fatalf("缺省上限=%d，期望 %d", st.Limit, spawnCapacityDefault)
	}
	if st.Limit != 8 {
		t.Fatalf("缺省上限=%d，期望 8（与 dsh maxActive 同款）", st.Limit)
	}
}

// TestRunnerSpawnCapacityInjection 显式注入：上限可覆盖，0=不限，负数=落 0（不限）。
func TestRunnerSpawnCapacityInjection(t *testing.T) {
	r := NewRunner(nil, nil, nil).WithSpawnCapacity(3)
	if got := r.SpawnCapacityStats().Limit; got != 3 {
		t.Fatalf("注入上限=%d，期望 3", got)
	}
	r2 := NewRunner(nil, nil, nil).WithSpawnCapacity(0)
	if got := r2.SpawnCapacityStats().Limit; got != 0 {
		t.Fatalf("limit=0 时=%d，期望 0（不限档）", got)
	}
	r3 := NewRunner(nil, nil, nil).WithSpawnCapacity(-5)
	if got := r3.SpawnCapacityStats().Limit; got != 0 {
		t.Fatalf("limit=-5 时=%d，期望 0（负数落不限，不落非法值）", got)
	}
}

// TestSpawnCapacityReleaseNotNegative 重复 release 不把计数打成负数（计数漂移的防线）。
func TestSpawnCapacityReleaseNotNegative(t *testing.T) {
	s := &spawnCapacityState{limit: 2}
	s.release()
	s.release()
	if got := s.Stats().Active; got != 0 {
		t.Fatalf("active=%d，期望 0（重复 release 不得打成负数）", got)
	}
}

// TestSpawnCapacityDecisionVocabulary 判定面收编 kernel scheduling（批次五百八十五）：
// 触顶的拒绝原因必须是**机器可判**的 in_flight_full（与 input_queue 的 queue_full
// 同族、处置不同）；不限档（limit<=0）恒放行——Policy 零值语义与旧行为逐字一致。
func TestSpawnCapacityDecisionVocabulary(t *testing.T) {
	s := &spawnCapacityState{limit: 2}
	if d := s.decide(1); !d.Admit {
		t.Fatalf("在途 1/2 应放行")
	}
	d := s.decide(2)
	if d.Admit {
		t.Fatal("在途 2/2 应拒")
	}
	if d.Reason != scheduling.ReasonInFlightFull {
		t.Fatalf("拒绝原因必须是 %q，实际 %q", scheduling.ReasonInFlightFull, d.Reason)
	}
	if d := (&spawnCapacityState{limit: 0}).decide(9999); !d.Admit {
		t.Fatal("不限档（limit<=0）应恒放行")
	}
}
