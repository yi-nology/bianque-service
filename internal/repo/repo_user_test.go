package repo

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func openUserTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	// :memory: 库随连接生灭——并发用例必须钉单连接，否则新连接拿到空库报 no such table。
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.User{}, &model.InviteCode{}, &model.QuotaUsage{}, &model.SessionShare{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// T2：配额 CAS——limit 内逐次成功，触顶后 0 行拒绝；并发扣减恰发 limit 张不超发。
func TestConsumeQuotaCAS(t *testing.T) {
	db := openUserTestDB(t)
	ctx := context.Background()
	day := "20260921"

	for i := 0; i < 3; i++ {
		if ok, err := ConsumeQuota(ctx, db, "anon:c1", day, 3); err != nil || !ok {
			t.Fatalf("第 %d 次扣减应成功: ok=%v err=%v", i+1, ok, err)
		}
	}
	if ok, err := ConsumeQuota(ctx, db, "anon:c1", day, 3); err != nil || ok {
		t.Fatalf("第 4 次应触顶: ok=%v err=%v", ok, err)
	}
	if used, _ := UsedToday(ctx, db, "anon:c1", day); used != 3 {
		t.Fatalf("已用量应 3, got %d", used)
	}
	// limit<=0 = 不限（恒真且不落库）。
	if ok, err := ConsumeQuota(ctx, db, "anon:c2", day, 0); err != nil || !ok {
		t.Fatalf("不限档应恒真: ok=%v err=%v", ok, err)
	}
	var n int64
	db.Model(&model.QuotaUsage{}).Where("identity = ?", "anon:c2").Count(&n)
	if n != 0 {
		t.Fatalf("不限档不应落库, got %d 行", n)
	}

	// 并发：20 协程抢 limit=5，恰 5 次成功（并发首扣 + 自增都在条件 UPDATE 保护下）。
	const limit, workers = 5, 20
	var mu sync.Mutex
	won := 0
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := ConsumeQuota(ctx, db, "anon:race", day, limit)
			if err != nil {
				t.Errorf("并发扣减错误: %v", err)
			}
			if ok {
				mu.Lock()
				won++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if won != limit {
		t.Fatalf("并发扣减应恰 %d 次成功, got %d", limit, won)
	}
}

// T2：邀请码生命周期——消费一次性、作废后不可消费、作废对已用码 no-op。
func TestInviteLifecycle(t *testing.T) {
	db := openUserTestDB(t)
	ctx := context.Background()

	if err := CreateInvite(ctx, db, "inv-1", "admin"); err != nil {
		t.Fatalf("建码: %v", err)
	}
	if ok, err := ConsumeInvite(ctx, db, "inv-1", "alice"); err != nil || !ok {
		t.Fatalf("首消应成功: ok=%v err=%v", ok, err)
	}
	if ok, _ := ConsumeInvite(ctx, db, "inv-1", "bob"); ok {
		t.Fatal("二次消费应失败")
	}
	if ok, _ := RevokeInvite(ctx, db, "inv-1"); ok {
		t.Fatal("已用码作废应 no-op")
	}
	if err := CreateInvite(ctx, db, "inv-2", "admin"); err != nil {
		t.Fatalf("建码2: %v", err)
	}
	if ok, _ := RevokeInvite(ctx, db, "inv-2"); !ok {
		t.Fatal("未用码应可作废")
	}
	if ok, _ := ConsumeInvite(ctx, db, "inv-2", "carol"); ok {
		t.Fatal("已作废码不可消费")
	}
	rows, err := ListInvites(ctx, db, 10)
	if err != nil || len(rows) != 2 {
		t.Fatalf("列表应 2 条: %v %v", rows, err)
	}
}

// T2：活跃分享豁免查询。
func TestHasActiveSessionShare(t *testing.T) {
	db := openUserTestDB(t)
	ctx := context.Background()

	if ok, _ := HasActiveSessionShare(ctx, db, "s1"); ok {
		t.Fatal("无分享应 false")
	}
	now := time.Now()
	db.Create(&model.SessionShare{Token: "t1", SessionID: "s1", CreatedAt: now})
	if ok, _ := HasActiveSessionShare(ctx, db, "s1"); !ok {
		t.Fatal("活跃分享应 true")
	}
	db.Model(&model.SessionShare{}).Where("token = ?", "t1").Update("revoked_at", now)
	if ok, _ := HasActiveSessionShare(ctx, db, "s1"); ok {
		t.Fatal("撤销后应 false")
	}
}
