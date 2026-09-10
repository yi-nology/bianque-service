package cluster

// PGLeaseStore 单测（DONE_CHECKLIST 4.4 / C1 选主底座）。
// 默认跳过；BQ_PG_DSN 设置时对真 PostgreSQL 验证原子获取/续约/释放与并发唯一 winner。

import (
	"context"
	"database/sql"
	"os"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func testLeaseDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("BQ_PG_DSN")
	if dsn == "" {
		t.Skip("BQ_PG_DSN 未设置，跳过 lease store PG 测试")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("打开 PG 失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestPGLeaseAcquireRenewRelease(t *testing.T) {
	db := testLeaseDB(t)
	ctx := context.Background()
	store := NewPGLeaseStore(db)
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	key := "test-lease-" + time.Now().Format("150405.000")
	// 清理残留
	_, _ = db.ExecContext(ctx, `DELETE FROM bq_lease WHERE key = $1`, key)

	ok, err := store.TryAcquire(ctx, key, "holder-a", time.Minute)
	if err != nil || !ok {
		t.Fatalf("首次获取应成功: ok=%v err=%v", ok, err)
	}
	// 他人获取失败（未过期）
	okB, err := store.TryAcquire(ctx, key, "holder-b", time.Minute)
	if err != nil || okB {
		t.Fatalf("他人未过期时不应抢走: ok=%v err=%v", okB, err)
	}
	// 本人续约成功
	okA2, err := store.TryAcquire(ctx, key, "holder-a", 2*time.Minute)
	if err != nil || !A2ok(okA2) {
		t.Fatalf("本人续约应成功: ok=%v err=%v", okA2, err)
	}
	// 释放后他人可获取
	if err := store.Release(ctx, key, "holder-a"); err != nil {
		t.Fatalf("Release: %v", err)
	}
	okB2, err := store.TryAcquire(ctx, key, "holder-b", time.Minute)
	if err != nil || !okB2 {
		t.Fatalf("释放后 B 应可获取: ok=%v err=%v", okB2, err)
	}
	// 非持有者释放无效
	if err := store.Release(ctx, key, "holder-a"); err != nil {
		t.Fatalf("非持有者 Release 不应报错: %v", err)
	}
	okA3, err := store.TryAcquire(ctx, key, "holder-a", time.Minute)
	if err != nil || okA3 {
		t.Fatalf("B 持有时 A 不应获取成功: ok=%v err=%v", okA3, err)
	}
	_ = store.Release(ctx, key, "holder-b")
}

func A2ok(v bool) bool { return v }

// 并发 N 副本抢同一 key：恰好 1 个 winner（行级约束原子性）。
func TestPGLeaseConcurrentSingleWinner(t *testing.T) {
	db := testLeaseDB(t)
	ctx := context.Background()
	store := NewPGLeaseStore(db)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	key := "test-lease-race-" + time.Now().Format("150405.000")
	_, _ = db.ExecContext(ctx, `DELETE FROM bq_lease WHERE key = $1`, key)
	t.Cleanup(func() { _, _ = db.ExecContext(ctx, `DELETE FROM bq_lease WHERE key = $1`, key) })

	const n = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	winners := 0
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ok, err := store.TryAcquire(ctx, key, "holder-"+string(rune('a'+i)), time.Minute)
			if err == nil && ok {
				mu.Lock()
				winners++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if winners != 1 {
		t.Fatalf("并发获取应恰好 1 winner，got %d", winners)
	}
}
