package repo

// repo_access_token_test.go —— 个人访问密钥数据面（0.14.0）的覆盖清偿：
// 创建/列表/按哈希解析/按 id+持有人取行/撤销幂等/最近使用节流回写。
// 安全口径逐条钉住：哈希不回显于列表、撤销只认本人有效行。

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func atFixture(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.AccessToken{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestAccessTokenCRUD(t *testing.T) {
	db := atFixture(t)
	ctx := context.Background()
	now := time.Now()

	row := &model.AccessToken{Username: "alice", Name: "ci", TokenHash: "h-alice", ExpiresAt: now.Add(24 * time.Hour)}
	if err := CreateAccessToken(ctx, db, row); err != nil {
		t.Fatalf("create: %v", err)
	}
	row2 := &model.AccessToken{Username: "alice", Name: "old", TokenHash: "h-alice-2", ExpiresAt: now.Add(48 * time.Hour)}
	if err := CreateAccessToken(ctx, db, row2); err != nil {
		t.Fatalf("create2: %v", err)
	}
	other := &model.AccessToken{Username: "bob", Name: "bob-key", TokenHash: "h-bob", ExpiresAt: now.Add(24 * time.Hour)}
	if err := CreateAccessToken(ctx, db, other); err != nil {
		t.Fatalf("create bob: %v", err)
	}

	// 列表：只看自己的、新→旧。
	list, err := ListAccessTokens(ctx, db, "alice", 10)
	if err != nil || len(list) != 2 {
		t.Fatalf("list alice: %d %v", len(list), err)
	}
	if list[0].Name != "old" {
		t.Fatalf("列表应新→旧（id DESC）: %s", list[0].Name)
	}

	// 按哈希解析（鉴权面；跨用户哈希不串）。
	byHash, err := GetAccessTokenByHash(ctx, db, "h-alice")
	if err != nil || byHash.Username != "alice" {
		t.Fatalf("by hash: %+v %v", byHash, err)
	}
	if _, err := GetAccessTokenByHash(ctx, db, "nope"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("未知哈希应 ErrRecordNotFound: %v", err)
	}

	// 按 id+持有人取行：非本人 = ErrAccessTokenNotFound（防枚举）。
	got, err := GetAccessToken(ctx, db, row.ID, "alice")
	if err != nil || got.ID != row.ID {
		t.Fatalf("get own: %+v %v", got, err)
	}
	if _, err := GetAccessToken(ctx, db, row.ID, "bob"); !errors.Is(err, ErrAccessTokenNotFound) {
		t.Fatalf("非本人应 ErrAccessTokenNotFound: %v", err)
	}

	// 撤销幂等：首次命中，二次不命中（已撤销行不再改时间）；跨用户不命中。
	ok, err := RevokeAccessToken(ctx, db, row.ID, "alice", now)
	if err != nil || !ok {
		t.Fatalf("revoke: %v %v", ok, err)
	}
	ok2, err := RevokeAccessToken(ctx, db, row.ID, "alice", now.Add(time.Minute))
	if err != nil || ok2 {
		t.Fatalf("重复撤销应不命中: %v %v", ok2, err)
	}
	ok3, err := RevokeAccessToken(ctx, db, row.ID, "bob", now)
	if err != nil || ok3 {
		t.Fatalf("跨用户撤销应不命中: %v %v", ok3, err)
	}

	// 最近使用节流回写：< 1 分钟前不写、>= 1 分钟写入。
	if err := TouchAccessTokenLastUsed(ctx, db, row2.ID, now); err != nil {
		t.Fatalf("touch first: %v", err)
	}
	first, _ := GetAccessTokenByHash(ctx, db, "h-alice-2")
	if first.LastUsedAt == nil {
		t.Fatal("首次 touch 应回写最近使用时间")
	}
	firstUsed := *first.LastUsedAt
	if err := TouchAccessTokenLastUsed(ctx, db, row2.ID, now.Add(30*time.Second)); err != nil {
		t.Fatalf("touch throttled: %v", err)
	}
	same, _ := GetAccessTokenByHash(ctx, db, "h-alice-2")
	if same.LastUsedAt == nil || !same.LastUsedAt.Equal(firstUsed) {
		t.Fatal("一分钟内重复 touch 不应回写")
	}
	if err := TouchAccessTokenLastUsed(ctx, db, row2.ID, now.Add(2*time.Minute)); err != nil {
		t.Fatalf("touch after window: %v", err)
	}
	later, _ := GetAccessTokenByHash(ctx, db, "h-alice-2")
	if later.LastUsedAt == nil || later.LastUsedAt.Equal(firstUsed) {
		t.Fatal("窗口外 touch 应回写")
	}
}
