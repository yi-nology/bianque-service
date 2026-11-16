package repo_test

// OIDC 流转态存储的 **PostgreSQL 方言**判据（批次五百八十二）。
//
// 为什么必须单独跑 PG：Take 的原子单次消费靠 `DELETE ... RETURNING`，SQLite 侧由
// 单测钉住（internal/repo/oidc_flow_store_test.go），而生产跑 PG——两种方言对
// RETURNING 的**回填行为**（gorm clause.Returning 是否把删除行扫回 dest）必须各验一次。
// 缺这一条时真红形态是「登录回调恒 ErrFlowInvalid」（RowsAffected 命中但 Flow 全空
// 被 Take 判成方言不支持），而单测全绿。
//
// 默认跳过（BQ_PG_DSN 未设置），与 pg_smoke_test.go 同口径。

import (
	"context"
	"sync"
	"testing"
	"time"

	goidc "github.com/yi-nology/gopkg/oidc"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func TestOidcFlowStorePostgres(t *testing.T) {
	dsn := testDSN()
	if dsn == "" {
		t.Skip("BQ_PG_DSN 未设置，跳过 OIDC flow store 的 PG 方言判定")
	}
	db, err := openPostgres(dsn)
	if err != nil {
		t.Fatalf("连 PG 失败: %v", err)
	}
	if err := db.AutoMigrate(&model.OidcFlow{}); err != nil {
		t.Fatalf("AutoMigrate 失败: %v", err)
	}
	s := repo.NewOidcFlowStore(db)
	ctx := context.Background()
	state := "pg-state-" + time.Now().Format("150405.000000000")

	if err := s.Save(ctx, state, goidc.Flow{Nonce: "n", Verifier: "v", Anchor: "a", CreatedAt: time.Now()}, time.Minute); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}

	// RETURNING 必须回填字段（方言不回填时 Take 会显式报错，不是静默空态）。
	got, ok, err := s.Take(ctx, state)
	if err != nil || !ok {
		t.Fatalf("首次 Take 应命中: ok=%v err=%v", ok, err)
	}
	if got.Nonce != "n" || got.Verifier != "v" || got.Anchor != "a" {
		t.Fatalf("RETURNING 回填不符: %+v", got)
	}
	// 单次消费。
	if _, ok, err := s.Take(ctx, state); err != nil || ok {
		t.Fatalf("二次 Take 必须不存在: ok=%v err=%v", ok, err)
	}

	// 并发恰好一个赢家（PG 上 DELETE ... WHERE 的行锁语义）。
	raceState := state + "-race"
	if err := s.Save(ctx, raceState, goidc.Flow{Nonce: "n"}, time.Minute); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins, errs := 0, 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, ok, err := s.Take(ctx, raceState)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs++
				return
			}
			if ok {
				wins++
			}
		}()
	}
	wg.Wait()
	if errs != 0 {
		t.Fatalf("并发 Take 不应报存储错误: %d", errs)
	}
	if wins != 1 {
		t.Fatalf("并发 Take 赢家必须恰好 1 个，实际 %d", wins)
	}
}
