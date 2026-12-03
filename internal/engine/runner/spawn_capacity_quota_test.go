package runner

// 跨副本 spawn 配额（批次五百八十八，kernel scheduling.QuotaStore 收编）：
// 两段式（本地 CAS → 全局账本）的三条语义——额度不足拒绝、存储故障 fail-open、
// 成功路径的租约必须归还。

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/yi-nology/goagent-kernel/scheduling"
)

// fakeQuotaStore 可编程账本桩：记录预占/归还，按需注入错误。
type fakeQuotaStore struct {
	mu         sync.Mutex
	reserveErr error
	reserves   []scheduling.QuotaLease
	releases   []scheduling.QuotaLease
}

func (f *fakeQuotaStore) Reserve(_ context.Context, resource string, n int64) (scheduling.QuotaLease, error) {
	if f.reserveErr != nil {
		return scheduling.QuotaLease{}, f.reserveErr
	}
	l := scheduling.QuotaLease{Resource: resource, Amount: n, Token: "tok-1"}
	f.mu.Lock()
	f.reserves = append(f.reserves, l)
	f.mu.Unlock()
	return l, nil
}

func (f *fakeQuotaStore) ReserveLease(_ context.Context, req scheduling.QuotaRequest) (scheduling.QuotaLease, error) {
	return f.Reserve(context.Background(), req.Resource, req.Amount)
}

func (f *fakeQuotaStore) Release(_ context.Context, lease scheduling.QuotaLease) error {
	f.mu.Lock()
	f.releases = append(f.releases, lease)
	f.mu.Unlock()
	return nil
}

// Reclaim / SweepExpired 桩：本包的 spawn 容量判定不触发回收（回收是账本自身维护），
// 实现只为满足 kernel 接口（编译期断言）。
func (f *fakeQuotaStore) Reclaim(context.Context, scheduling.QuotaLease) error { return nil }

func (f *fakeQuotaStore) SweepExpired(context.Context) (int, error) { return 0, nil }

func quotaCap(store scheduling.QuotaStore, limit int32) *spawnCapacityState {
	return &spawnCapacityState{limit: limit, quota: store, quotaResource: "spawn"}
}

// TestSpawnQuotaExhaustedRejects 跨副本额度不足 ⇒ 拒绝，且**本地名额必须回滚**
// （否则本地计数会被一次被拒的请求永久占掉一格）。
func TestSpawnQuotaExhaustedRejects(t *testing.T) {
	store := &fakeQuotaStore{reserveErr: scheduling.ErrQuotaExhausted}
	s := quotaCap(store, 4)
	rel, ok := s.acquire(context.Background())
	if ok || rel != nil {
		t.Fatal("账本额度不足时应拒绝，且不返回 release")
	}
	st := s.Stats()
	if st.Active != 0 {
		t.Fatalf("被拒的请求不得占用本地名额，实际 active=%d", st.Active)
	}
	if st.Rejected != 1 {
		t.Fatalf("拒绝必须留痕，实际 rejected=%d", st.Rejected)
	}
}

// TestSpawnQuotaStoreErrorFailOpen 账本故障 ⇒ **fail-open**（本次放行，本地闸仍生效）
// + 留痕。口径：拒绝一切 spawn 会把一次 DB 抖动放大成「所有专家派工全挂」。
func TestSpawnQuotaStoreErrorFailOpen(t *testing.T) {
	store := &fakeQuotaStore{reserveErr: errors.New("db down")}
	s := quotaCap(store, 2)
	rel, ok := s.acquire(context.Background())
	if !ok {
		t.Fatal("账本故障应 fail-open（本地闸仍生效）")
	}
	rel()
	if st := s.Stats(); st.QuotaFails != 1 {
		t.Fatalf("fail-open 必须留痕（QuotaFails=1），实际 %d", st.QuotaFails)
	}
	if st := s.Stats(); st.Active != 0 {
		t.Fatalf("release 后本地名额应归还，实际 active=%d", st.Active)
	}
}

// TestSpawnQuotaReserveAndRelease 正常路径：预占一次、归还一次（凭令牌）。
func TestSpawnQuotaReserveAndRelease(t *testing.T) {
	store := &fakeQuotaStore{}
	s := quotaCap(store, 2)
	rel, ok := s.acquire(context.Background())
	if !ok {
		t.Fatal("应放行")
	}
	store.mu.Lock()
	if len(store.reserves) != 1 || store.reserves[0].Resource != "spawn" || store.reserves[0].Amount != 1 {
		t.Fatalf("应预占 1 个 spawn 额度，实际 %+v", store.reserves)
	}
	store.mu.Unlock()
	rel()
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.releases) != 1 || store.releases[0].Token != "tok-1" {
		t.Fatalf("应凭令牌归还一次，实际 %+v", store.releases)
	}
	if st := s.Stats(); st.Active != 0 {
		t.Fatalf("release 后本地名额应归还，实际 active=%d", st.Active)
	}
}

// TestSpawnQuotaLocalLimitStillApplies 两段式：本地闸先拒（额度面根本不碰账本）。
func TestSpawnQuotaLocalLimitStillApplies(t *testing.T) {
	store := &fakeQuotaStore{}
	s := quotaCap(store, 1)
	if _, ok := s.acquire(context.Background()); !ok {
		t.Fatal("首个应放行")
	}
	if _, ok := s.acquire(context.Background()); ok {
		t.Fatal("本地闸满员时应拒（本地先于账本）")
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.reserves) != 1 {
		t.Fatalf("本地被拒的请求不得碰账本，实际预占 %d 次", len(store.reserves))
	}
}
