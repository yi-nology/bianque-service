package access

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

// fixture 建库 + 一枚可用账号（alice/user）+ 服务实例。
func fixture(t *testing.T) (*Svc, *gorm.DB, identity.Viewer) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.User{}, &model.AccessToken{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.User{Username: "alice", Role: "user"}).Error; err != nil {
		t.Fatal(err)
	}
	users := identity.NewUserSvc(db, time.Minute)
	return NewSvc(db, users), db, identity.Viewer{Identity: "alice", Role: "user"}
}

// TestCreateResolveRevoke 主链路：签发 → 解析（当前角色）→ 撤销后失效；明文带前缀且
// 库内只存哈希（不可回读）。
func TestCreateResolveRevoke(t *testing.T) {
	svc, db, v := fixture(t)
	ctx := context.Background()
	row, secret, err := svc.Create(ctx, v, "CI 脚本", 30)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(secret, TokenPrefix) || len(secret) < len(TokenPrefix)+20 {
		t.Fatalf("明文形态不符: %q", secret)
	}
	if row.TokenHash == "" || strings.Contains(secret, row.TokenHash) {
		t.Fatal("库内应是哈希而非明文")
	}
	var stored model.AccessToken
	if err := db.First(&stored, row.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.TokenHash == secret {
		t.Fatal("明文不得落库")
	}
	user, role, ok := svc.Resolve(ctx, secret)
	if !ok || user != "alice" || role != "user" {
		t.Fatalf("有效密钥应解析为 alice/user: %q %q %v", user, role, ok)
	}
	// 篡改/未知明文一律拒绝
	for _, bad := range []string{"", "bqpat_", secret + "x", "not-a-token"} {
		if _, _, ok := svc.Resolve(ctx, bad); ok {
			t.Fatalf("无效明文不得通过: %q", bad)
		}
	}
	// 列表只含自己的
	list, err := svc.List(ctx, v, 50)
	if err != nil || len(list) != 1 {
		t.Fatalf("列表应 1 条: %v %d", err, len(list))
	}
	// 撤销幂等
	if err := svc.Revoke(ctx, v, row.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.Revoke(ctx, v, row.ID); err != nil {
		t.Fatalf("重复撤销应幂等: %v", err)
	}
	if _, _, ok := svc.Resolve(ctx, secret); ok {
		t.Fatal("撤销后不得通过")
	}
}

// TestResolveExpiryAndEpoch 到期 / 改密代次失配 两条失效面。
func TestResolveExpiryAndEpoch(t *testing.T) {
	svc, db, v := fixture(t)
	ctx := context.Background()
	row, secret, err := svc.Create(ctx, v, "expire", 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := svc.Resolve(ctx, secret); !ok {
		t.Fatal("未到期应有效")
	}
	past := time.Now().Add(-time.Hour)
	if err := db.Model(&model.AccessToken{}).Where("id = ?", row.ID).UpdateColumn("expires_at", past).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, ok := svc.Resolve(ctx, secret); ok {
		t.Fatal("到期后不得通过")
	}

	// 代次失配：改密（epoch+1）后旧密钥作废
	row2, secret2, err := svc.Create(ctx, v, "epoch", 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := svc.Resolve(ctx, secret2); !ok {
		t.Fatal("代次未变应有效")
	}
	if err := db.Model(&model.User{}).Where("username = ?", "alice").UpdateColumn("token_epoch", 1).Error; err != nil {
		t.Fatal(err)
	}
	// 账号缓存 30s：直接改库绕过 SetRole 的失效面 ⇒ 用新实例读最新代次（生产侧改密
	// 走 UserSvc.SetRole/ChangePassword 的失效路径，不存在该窗口）。
	fresh := NewSvc(db, identity.NewUserSvc(db, time.Minute))
	if _, _, ok := fresh.Resolve(ctx, secret2); ok {
		t.Fatal("改密代次递增后旧密钥应作废")
	}
	_ = row2
}

// TestListRevokeIsolation 只能看/撤自己的密钥；别人的 id 一律 404 语义。
func TestListRevokeIsolation(t *testing.T) {
	svc, db, v := fixture(t)
	ctx := context.Background()
	if err := db.Create(&model.User{Username: "bob", Role: "user"}).Error; err != nil {
		t.Fatal(err)
	}
	bob := identity.Viewer{Identity: "bob", Role: "user"}
	row, _, err := svc.Create(ctx, bob, "bob-key", 7)
	if err != nil {
		t.Fatal(err)
	}
	if list, _ := svc.List(ctx, v, 50); len(list) != 0 {
		t.Fatalf("alice 不应看到 bob 的密钥: %d", len(list))
	}
	if err := svc.Revoke(ctx, v, row.ID); err == nil {
		t.Fatal("不得撤销他人密钥")
	}
	if list, _ := svc.List(ctx, bob, 50); len(list) != 1 || list[0].RevokedAt != nil {
		t.Fatalf("bob 的密钥应仍有效: %+v", list)
	}
}

// TestCreateValidation 入参闭集：名称/有效期；匿名不可签发。
func TestCreateValidation(t *testing.T) {
	svc, _, v := fixture(t)
	ctx := context.Background()
	if _, _, err := svc.Create(ctx, v, "  ", 30); err == nil {
		t.Fatal("空名称应拒")
	}
	if _, _, err := svc.Create(ctx, v, "x", 0); err != nil {
		t.Fatalf("缺省有效期应可用: %v", err)
	}
	if _, _, err := svc.Create(ctx, v, "x", 366); err == nil {
		t.Fatal("超长有效期应拒")
	}
	if _, _, err := svc.Create(ctx, identity.Viewer{Identity: "anon:1", Role: "anonymous"}, "x", 30); err == nil {
		t.Fatal("匿名不得签发")
	}
}
