package repo

// OIDC 流转态存储语义（批次五百八十二，gopkg v0.3.0 的 StateStore 契约）：
// 单次消费 / 过期即不存在 / 并发只有一个赢家 / 惰性清理 / 不同 state 互不影响。

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	goidc "github.com/yi-nology/gopkg/oidc"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func oidcFlowFixture(t *testing.T) (*OidcFlowStore, *gorm.DB) {
	t.Helper()
	// shared cache：并发 Take 用例需要**多条连接看到同一份内存库**；
	// 否则每条连接各是一个空库，用例会以「谁都取不到」的形态假绿。
	db, err := gorm.Open(sqlite.Open("file:oidcflow?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.OidcFlow{}); err != nil {
		t.Fatal(err)
	}
	return NewOidcFlowStore(db), db
}

// TestOidcFlowStoreSingleUse 单次消费：第二次 Take 必须「不存在」，且字段原样往返。
func TestOidcFlowStoreSingleUse(t *testing.T) {
	s, _ := oidcFlowFixture(t)
	ctx := context.Background()
	flow := goidc.Flow{Nonce: "n-1", Verifier: "v-1", Anchor: "client-1", CreatedAt: time.Now()}
	if err := s.Save(ctx, "state-1", flow, time.Minute); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Take(ctx, "state-1")
	if err != nil || !ok {
		t.Fatalf("首次 Take 应命中: ok=%v err=%v", ok, err)
	}
	if got.Nonce != "n-1" || got.Verifier != "v-1" || got.Anchor != "client-1" {
		t.Fatalf("字段往返不符: %+v", got)
	}
	if _, ok, err := s.Take(ctx, "state-1"); err != nil || ok {
		t.Fatalf("二次 Take 必须不存在（单次消费）: ok=%v err=%v", ok, err)
	}
}

// TestOidcFlowStoreExpired 过期即不存在——过期 Flow 拿去做 code 交换没有意义，
// 且不能与「已被消费」混同（两者对上游都是 false，但语义上都不该返回内容）。
func TestOidcFlowStoreExpired(t *testing.T) {
	s, _ := oidcFlowFixture(t)
	ctx := context.Background()
	if err := s.Save(ctx, "state-exp", goidc.Flow{Nonce: "n"}, 5*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if _, ok, err := s.Take(ctx, "state-exp"); err != nil || ok {
		t.Fatalf("过期 state 不应命中: ok=%v err=%v", ok, err)
	}
}

// TestOidcFlowStoreConcurrentTake 并发下**恰好一个赢家**（跨副本正确性的核心判据）：
// 若实现退化成「先读后删」，两个并发回调都会拿到 flow 并各自换一次 code。
func TestOidcFlowStoreConcurrentTake(t *testing.T) {
	s, _ := oidcFlowFixture(t)
	ctx := context.Background()
	if err := s.Save(ctx, "state-race", goidc.Flow{Nonce: "n"}, time.Minute); err != nil {
		t.Fatal(err)
	}
	const workers = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	errs := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, ok, err := s.Take(ctx, "state-race")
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
		t.Fatalf("并发 Take 不应报存储错误（错误被当成输家就是假绿）: %d 个错误", errs)
	}
	if wins != 1 {
		t.Fatalf("并发 Take 赢家必须恰好 1 个，实际 %d", wins)
	}
}

// TestOidcFlowStoreLazyCleanup Save 顺带清理过期行（表规模不随登录量无界增长）。
func TestOidcFlowStoreLazyCleanup(t *testing.T) {
	s, db := oidcFlowFixture(t)
	ctx := context.Background()
	if err := s.Save(ctx, "old", goidc.Flow{Nonce: "n"}, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if err := s.Save(ctx, "new", goidc.Flow{Nonce: "n"}, time.Minute); err != nil {
		t.Fatal(err)
	}
	var rows int64
	if err := db.Model(&model.OidcFlow{}).Where("state = ?", "old").Count(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Fatalf("过期的旧行应被惰性清理删掉，实际仍在（%d 行）", rows)
	}
}

// TestOidcFlowStoreDistinctStates 不同 state 互不影响（按主键取删，不误伤他流）。
func TestOidcFlowStoreDistinctStates(t *testing.T) {
	s, _ := oidcFlowFixture(t)
	ctx := context.Background()
	for _, st := range []string{"a", "b"} {
		if err := s.Save(ctx, st, goidc.Flow{Nonce: st}, time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	if got, ok, err := s.Take(ctx, "a"); err != nil || !ok || got.Nonce != "a" {
		t.Fatalf("取 a 失败: ok=%v err=%v flow=%+v", ok, err, got)
	}
	if got, ok, err := s.Take(ctx, "b"); err != nil || !ok || got.Nonce != "b" {
		t.Fatalf("b 应不受影响: ok=%v err=%v flow=%+v", ok, err, got)
	}
}
