package repo

// 跨副本并发配额账本（批次五百八十八，kernel scheduling.QuotaStore 收编）：
// 整单预占 / 凭令牌归还 / 过期回收 / 超释放显式拒。

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/yi-nology/goagent-kernel/scheduling"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func quotaFixture(t *testing.T, opts ...QuotaStoreOption) (*QuotaStore, *gorm.DB) {
	t.Helper()
	// shared cache + **每个用例独立库名**：fixed name 会让所有用例共用一份内存库，
	// 上一个用例的 used/租约串到下一个（首版即因此红）。并发用例另需多条连接看到
	// 同一份库；SQLite 单写者 ⇒ 池限 1，避免共享缓存下的库级死锁。
	dsn := "file:quota_" + t.Name() + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.QuotaLedger{}, &model.QuotaLease{}); err != nil {
		t.Fatal(err)
	}
	return NewQuotaStore(db, opts...), db
}

// TestQuotaStoreReserveRelease 预占 → 归还 → 余额复原；账本「正在跑几个」是事实。
func TestQuotaStoreReserveRelease(t *testing.T) {
	s, _ := quotaFixture(t)
	ctx := context.Background()
	if err := s.EnsureLimit(ctx, "spawn", 2); err != nil {
		t.Fatal(err)
	}
	lease, err := s.Reserve(ctx, "spawn", 1)
	if err != nil {
		t.Fatal(err)
	}
	if lease.Token == "" || lease.Resource != "spawn" || lease.Amount != 1 {
		t.Fatalf("租约字段不符: %+v", lease)
	}
	if u, _ := s.Usage(ctx, "spawn"); u.Used != 1 || u.Limit != 2 || u.Remaining() != 1 {
		t.Fatalf("预占后账目不符: %+v", u)
	}
	if err := s.Release(ctx, lease); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.Usage(ctx, "spawn"); u.Used != 0 {
		t.Fatalf("归还后应清零，实际 used=%d", u.Used)
	}
}

// TestQuotaStoreExhausted 余额不足整单拒绝（不做部分占用），且**失败不占额度**。
func TestQuotaStoreExhausted(t *testing.T) {
	s, _ := quotaFixture(t)
	ctx := context.Background()
	if err := s.EnsureLimit(ctx, "spawn", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reserve(ctx, "spawn", 1); err != nil {
		t.Fatal(err)
	}
	_, err := s.Reserve(ctx, "spawn", 1)
	if !errors.Is(err, scheduling.ErrQuotaExhausted) {
		t.Fatalf("应报 ErrQuotaExhausted，实际 %v", err)
	}
	if u, _ := s.Usage(ctx, "spawn"); u.Used != 1 {
		t.Fatalf("被拒的预占不得占额度，实际 used=%d", u.Used)
	}
	// 未登记资源 = 上限 0 = 拒绝（fail-closed，不是不限）。
	if _, err := s.Reserve(ctx, "unregistered", 1); !errors.Is(err, scheduling.ErrQuotaExhausted) {
		t.Fatalf("未登记资源应 fail-closed，实际 %v", err)
	}
}

// TestQuotaStoreOverRelease 重复释放/伪造令牌 ⇒ ErrOverRelease（账不平是 bug，不钳位吞掉）。
func TestQuotaStoreOverRelease(t *testing.T) {
	s, _ := quotaFixture(t)
	ctx := context.Background()
	if err := s.EnsureLimit(ctx, "spawn", 1); err != nil {
		t.Fatal(err)
	}
	lease, err := s.Reserve(ctx, "spawn", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Release(ctx, lease); err != nil {
		t.Fatal(err)
	}
	if err := s.Release(ctx, lease); !errors.Is(err, scheduling.ErrOverRelease) {
		t.Fatalf("重复释放应报 ErrOverRelease，实际 %v", err)
	}
	// 伪造令牌：账不动。
	if u, _ := s.Usage(ctx, "spawn"); u.Used != 0 {
		t.Fatalf("重复释放后 used 应仍为 0，实际 %d", u.Used)
	}
	if err := s.Release(ctx, scheduling.QuotaLease{Token: "forged"}); !errors.Is(err, scheduling.ErrOverRelease) {
		t.Fatalf("伪造令牌应报 ErrOverRelease，实际 %v", err)
	}
}

// TestQuotaStoreExpiredSweep 过期租约被惰性回收：**进程崩溃后额度必须能回来**，
// 否则全局配额会永久漏账（这才是跨副本账本必须做 TTL 的理由）。
func TestQuotaStoreExpiredSweep(t *testing.T) {
	now := time.Unix(0, 0)
	s, _ := quotaFixture(t, WithQuotaClock(func() time.Time { return now }), WithQuotaLeaseTTL(time.Minute))
	ctx := context.Background()
	if err := s.EnsureLimit(ctx, "spawn", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reserve(ctx, "spawn", 1); err != nil {
		t.Fatal(err)
	}
	// 时间前进到租约过期之后：下一次 Reserve 先 sweep，额度回来。
	now = now.Add(2 * time.Minute)
	if _, err := s.Reserve(ctx, "spawn", 1); err != nil {
		t.Fatalf("过期租约应被回收后允许预占，实际 %v", err)
	}
	if u, _ := s.Usage(ctx, "spawn"); u.Used != 1 {
		t.Fatalf("sweep 后账应只剩本次预占（used=1），实际 %d", u.Used)
	}
}

// TestQuotaStoreConcurrentReserve 并发预占：上限 N ⇒ 恰好 N 个成功（跨副本账本的
// 核心判据——条件更新是存储侧一次原子操作）。
func TestQuotaStoreConcurrentReserve(t *testing.T) {
	s, _ := quotaFixture(t)
	ctx := context.Background()
	if err := s.EnsureLimit(ctx, "spawn", 3); err != nil {
		t.Fatal(err)
	}
	const workers = 10
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, refused := 0, 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Reserve(ctx, "spawn", 1)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				ok++
			case errors.Is(err, scheduling.ErrQuotaExhausted):
				refused++
			}
		}()
	}
	wg.Wait()
	if ok != 3 || refused != 7 {
		t.Fatalf("上限 3 应恰好 3 成功 7 拒，实际成功 %d 拒 %d", ok, refused)
	}
	if u, _ := s.Usage(ctx, "spawn"); u.Used != 3 {
		t.Fatalf("账应记 3，实际 %d", u.Used)
	}
}

// TestQuotaStoreEnsureLimitUpdates 上限只由配置面写：改配置即改上限，已占用保留。
func TestQuotaStoreEnsureLimitUpdates(t *testing.T) {
	s, _ := quotaFixture(t)
	ctx := context.Background()
	if err := s.EnsureLimit(ctx, "spawn", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reserve(ctx, "spawn", 1); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureLimit(ctx, "spawn", 4); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.Usage(ctx, "spawn"); u.Limit != 4 || u.Used != 1 {
		t.Fatalf("改上限不应动已占用: %+v", u)
	}
	if _, err := s.Reserve(ctx, "spawn", 3); err != nil {
		t.Fatalf("新上限下应可再占 3，实际 %v", err)
	}
}

// fakeTaskOracle 可编程任务租约判定面：alive/err 决定 Reclaim 的归属判据。
type fakeTaskOracle struct {
	alive  bool
	err    error
	called int
}

func (f *fakeTaskOracle) TaskLeaseAlive(context.Context, string) (bool, error) {
	f.called++
	return f.alive, f.err
}

// TestQuotaStoreReserveLeaseFields ReserveLease 必须把归属与有效期**落库**并回填
// （只看返回值不看库 = 假验证：SweepExpired 读的是存储行）。
func TestQuotaStoreReserveLeaseFields(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	s, _ := quotaFixture(t, WithQuotaClock(func() time.Time { return now }))
	ctx := context.Background()
	if err := s.EnsureLimit(ctx, "spawn", 2); err != nil {
		t.Fatal(err)
	}
	lease, err := s.ReserveLease(ctx, scheduling.QuotaRequest{
		Resource: "spawn", Amount: 1, TaskID: "task-1", Owner: "replica-a", TTL: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	if lease.TaskID != "task-1" || lease.Owner != "replica-a" ||
		!lease.Until.Equal(now.Add(time.Minute)) {
		t.Fatalf("返回值未回填归属/有效期: %+v", lease)
	}
	var rows []model.QuotaLease
	if err := s.db.Where("token = ?", lease.Token).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].TaskID != "task-1" || rows[0].Owner != "replica-a" ||
		!rows[0].ExpiresAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("存储行未落归属/有效期: %+v", rows)
	}
}

// TestQuotaStoreReclaimJudgments Reclaim 三条判据：未到期拒 / 关联任务无判定面
// fail-closed / 任务仍活拒 / 任务已死才回收；回收后迟到 Release 必 ErrOverRelease。
func TestQuotaStoreReclaimJudgments(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	clock := func() time.Time { return now }
	oracle := &fakeTaskOracle{alive: true}
	s, _ := quotaFixture(t, WithQuotaClock(clock), WithQuotaLeaseOracle(oracle))
	ctx := context.Background()
	if err := s.EnsureLimit(ctx, "spawn", 4); err != nil {
		t.Fatal(err)
	}

	// ① 未到期：不得回收（Worker 可能还在真跑）。
	lease, err := s.ReserveLease(ctx, scheduling.QuotaRequest{
		Resource: "spawn", Amount: 1, TaskID: "task-live", TTL: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Reclaim(ctx, lease); !errors.Is(err, scheduling.ErrLeaseNotExpired) {
		t.Fatalf("未到期应报 ErrLeaseNotExpired，实际 %v", err)
	}
	if u, _ := s.Usage(ctx, "spawn"); u.Used != 1 {
		t.Fatalf("未到期回收不得改账，实际 used=%d", u.Used)
	}

	// ② 到期 + 任务租约仍有效：不得抢配额。
	now = now.Add(2 * time.Minute)
	if err := s.Reclaim(ctx, lease); !errors.Is(err, scheduling.ErrLeaseStillHeld) {
		t.Fatalf("任务仍活应报 ErrLeaseStillHeld，实际 %v", err)
	}
	if u, _ := s.Usage(ctx, "spawn"); u.Used != 1 {
		t.Fatalf("任务仍活时回收不得改账，实际 used=%d", u.Used)
	}

	// ③ 任务租约失效：回收成功 + 账回到 0；迟到的 Release 被拒且不改账。
	oracle.alive = false
	if err := s.Reclaim(ctx, lease); err != nil {
		t.Fatalf("任务失效后应可回收，实际 %v", err)
	}
	if u, _ := s.Usage(ctx, "spawn"); u.Used != 0 {
		t.Fatalf("回收后账应清零，实际 used=%d", u.Used)
	}
	if err := s.Release(ctx, lease); !errors.Is(err, scheduling.ErrOverRelease) {
		t.Fatalf("回收后迟到 Release 应报 ErrOverRelease，实际 %v", err)
	}
	if u, _ := s.Usage(ctx, "spawn"); u.Used != 0 {
		t.Fatalf("迟到 Release 不得改账，实际 used=%d", u.Used)
	}

	// ④ 判定面故障：判不动 ⇒ 不回收且错误上抛（不能让一次 DB 抖动变成抢配额）。
	lease2, err := s.ReserveLease(ctx, scheduling.QuotaRequest{
		Resource: "spawn", Amount: 1, TaskID: "task-err", TTL: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute)
	oracle.err = errors.New("oracle down")
	if err := s.Reclaim(ctx, lease2); err == nil || errors.Is(err, scheduling.ErrLeaseStillHeld) {
		t.Fatalf("判定面故障应原样上抛（不得当可回收），实际 %v", err)
	}
	if u, _ := s.Usage(ctx, "spawn"); u.Used != 1 {
		t.Fatalf("判定面故障时不得改账，实际 used=%d", u.Used)
	}
}

// TestQuotaStoreReclaimNoOracleFailsClosed 带 TaskID 但未注入判定面 ⇒ fail-closed
// （「判不动」≠「可以回收」）。
func TestQuotaStoreReclaimNoOracleFailsClosed(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	s, _ := quotaFixture(t, WithQuotaClock(func() time.Time { return now }))
	ctx := context.Background()
	if err := s.EnsureLimit(ctx, "spawn", 1); err != nil {
		t.Fatal(err)
	}
	lease, err := s.ReserveLease(ctx, scheduling.QuotaRequest{
		Resource: "spawn", Amount: 1, TaskID: "task-1", TTL: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute)
	if err := s.Reclaim(ctx, lease); !errors.Is(err, scheduling.ErrNoLeaseOracle) {
		t.Fatalf("缺判定面应报 ErrNoLeaseOracle，实际 %v", err)
	}
	if u, _ := s.Usage(ctx, "spawn"); u.Used != 1 {
		t.Fatalf("fail-closed 不得改账，实际 used=%d", u.Used)
	}
}

// TestQuotaStoreSweepExpiredCountAndNoExpiry SweepExpired 返回实际回收条数；
// **不限期租约（TTL=0）永不被回收**（零值到期时间不得被当成「很久以前」）。
func TestQuotaStoreSweepExpiredCountAndNoExpiry(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	s, _ := quotaFixture(t, WithQuotaClock(func() time.Time { return now }))
	ctx := context.Background()
	if err := s.EnsureLimit(ctx, "spawn", 4); err != nil {
		t.Fatal(err)
	}
	// 两条限期租约 + 一条不限期租约。
	for _, ttl := range []time.Duration{time.Minute, time.Minute, 0} {
		if _, err := s.ReserveLease(ctx, scheduling.QuotaRequest{
			Resource: "spawn", Amount: 1, TTL: ttl,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if u, _ := s.Usage(ctx, "spawn"); u.Used != 3 {
		t.Fatalf("预占后 used 应为 3，实际 %d", u.Used)
	}
	now = now.Add(2 * time.Minute)
	n, err := s.SweepExpired(ctx)
	if err != nil {
		t.Fatalf("sweep 应成功，实际 %v", err)
	}
	if n != 2 {
		t.Fatalf("应回收 2 条限期租约（不限期不回收），实际 %d", n)
	}
	if u, _ := s.Usage(ctx, "spawn"); u.Used != 1 {
		t.Fatalf("回收后只剩不限期那条（used=1），实际 %d", u.Used)
	}
	// 再扫一次：无可回收 ⇒ 0（幂等，不重复减账）。
	if n, err := s.SweepExpired(ctx); err != nil || n != 0 {
		t.Fatalf("重复 sweep 应 0/无错，实际 n=%d err=%v", n, err)
	}
	if u, _ := s.Usage(ctx, "spawn"); u.Used != 1 {
		t.Fatalf("重复 sweep 不得重复减账，实际 used=%d", u.Used)
	}
}
