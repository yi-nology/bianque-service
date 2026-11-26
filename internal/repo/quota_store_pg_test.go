package repo_test

// 跨副本配额账本的 **PostgreSQL 方言**判据（批次五百八十八）。
//
// 为什么必须单独跑 PG：Reserve 的整单裁决靠条件更新、Release 靠
// `DELETE ... RETURNING`，两者在 PG 上的可执行性与回填行为必须各验一次
// （SQLite 侧见 internal/repo/quota_store_test.go）。缺这一条时真红形态是
// 「Release 恒 ErrOverRelease / 预占恒拒」，而单测全绿。
//
// 默认跳过（BQ_PG_DSN 未设置），与 pg_smoke_test.go 同口径。

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/oagentkit/goagent-kernel/scheduling"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func TestQuotaStorePostgres(t *testing.T) {
	dsn := testDSN()
	if dsn == "" {
		t.Skip("BQ_PG_DSN 未设置，跳过配额账本的 PG 方言判定")
	}
	db, err := openPostgres(dsn)
	if err != nil {
		t.Fatalf("连 PG 失败: %v", err)
	}
	if err := db.AutoMigrate(&model.QuotaLedger{}, &model.QuotaLease{}); err != nil {
		t.Fatalf("AutoMigrate 失败: %v", err)
	}
	s := repo.NewQuotaStore(db)
	ctx := context.Background()
	// 每次跑用独立资源键，避免与同库其它用例串账。
	resource := "pg-spawn-" + time.Now().Format("150405.000000000")

	if err := s.EnsureLimit(ctx, resource, 2); err != nil {
		t.Fatal(err)
	}
	lease, err := s.Reserve(ctx, resource, 1)
	if err != nil {
		t.Fatalf("首次预占应成功: %v", err)
	}
	if _, err := s.Reserve(ctx, resource, 1); err != nil {
		t.Fatalf("第二次预占应成功（上限 2）: %v", err)
	}
	if _, err := s.Reserve(ctx, resource, 1); !errors.Is(err, scheduling.ErrQuotaExhausted) {
		t.Fatalf("超上限应报 ErrQuotaExhausted，实际 %v", err)
	}
	// DELETE ... RETURNING 必须回填（否则 Release 判 OverRelease）。
	if err := s.Release(ctx, lease); err != nil {
		t.Fatalf("PG 上 Release 必须成功（RETURNING 回填）: %v", err)
	}
	if u, err := s.Usage(ctx, resource); err != nil || u.Used != 1 {
		t.Fatalf("归还后 used 应为 1，实际 %+v err=%v", u, err)
	}

	// 并发：上限 3 ⇒ 恰好 3 个成功（条件更新在 PG 上的原子性）。
	raceResource := resource + "-race"
	if err := s.EnsureLimit(ctx, raceResource, 3); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, refused := 0, 0
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Reserve(ctx, raceResource, 1)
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
}
