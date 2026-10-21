package repo

// 身份面（账户 / OIDC 绑定 / 角色）数据访问的行为判定（覆盖率补齐批次）：
//
// repo_user_test.go 已覆盖配额 CAS / 邀请码生命周期 / 活跃分享豁免；
// 本文件只补**账户面**：
//  1. CountUsers：账户总数（admin 播种判定：0=空库需播种）；
//  2. GetUserByUsername：不存在时**原样返回 gorm.ErrRecordNotFound**（不包 404）；
//  3. TouchUserLogin / UpdateUserPassword：列级写，不得顺带改其他列；
//  4. GetUserByOidcSub：按 sub 取账号（本地账号 oidc_sub 为 NULL ⇒ 不命中）；
//     BindUserOidcSub 绑定后按 sub 可查到；
//  5. SetUserRole 返回受影响行数（0=用户不存在）；
//  6. CountAdmins：只数 role=admin 且**未停用**的账户（最后一个 admin 不可降）。

import (
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func seedUser(t *testing.T, db *gorm.DB, username, role string) *model.User {
	t.Helper()
	u := &model.User{Username: username, PwdHash: "hash-" + username, Role: role}
	if err := CreateUser(t.Context(), db, u); err != nil {
		t.Fatalf("建账户失败: %v", err)
	}
	return u
}

// 判据 1：账户总数。
func TestCountUsers(t *testing.T) {
	db, ctx := repoFixture(t)
	n, err := CountUsers(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("空库应为 0（admin 播种判定）: %d", n)
	}
	seedUser(t, db, "alice", "user")
	seedUser(t, db, "bob", "user")
	n, err = CountUsers(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("应有 2 个账户: %d", n)
	}
}

// 判据 2：按登录名取账户；不存在 ⇒ 原样 ErrRecordNotFound。
func TestGetUserByUsername(t *testing.T) {
	db, ctx := repoFixture(t)
	u := seedUser(t, db, "alice", "user")

	got, err := GetUserByUsername(ctx, db, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != u.ID || got.Username != "alice" {
		t.Fatalf("账户应如实返回: %+v", got)
	}
	_, err = GetUserByUsername(ctx, db, "ghost")
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("不存在应原样返回 ErrRecordNotFound: %v", err)
	}
}

// 判据 3：登录时间戳与改密是列级写。
func TestTouchUserLoginAndUpdatePassword(t *testing.T) {
	db, ctx := repoFixture(t)
	u := seedUser(t, db, "alice", "user")

	TouchUserLogin(ctx, db, u.ID)
	got, err := GetUserByUsername(ctx, db, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if got.LastLoginAt == nil {
		t.Fatal("最近登录时间应落库")
	}
	if got.PwdHash != "hash-alice" {
		t.Fatalf("登录时间戳不得改密码列: %q", got.PwdHash)
	}

	if err := UpdateUserPassword(ctx, db, u.ID, "new-hash"); err != nil {
		t.Fatal(err)
	}
	got, err = GetUserByUsername(ctx, db, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if got.PwdHash != "new-hash" {
		t.Fatalf("口令散列应落库: %q", got.PwdHash)
	}
	if got.LastLoginAt == nil {
		t.Fatalf("改密不得清掉登录时间戳: %v", got.LastLoginAt)
	}
}

// 判据 4：OIDC sub 绑定与反查（本地账号 sub 为 NULL ⇒ 不命中）。
func TestUserOidcSubBinding(t *testing.T) {
	db, ctx := repoFixture(t)
	u := seedUser(t, db, "alice", "user")

	// 本地账号（oidc_sub 为 NULL）按 sub 查不到
	if _, err := GetUserByOidcSub(ctx, db, "sub-1"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("未绑定应查不到: %v", err)
	}
	if err := BindUserOidcSub(ctx, db, u.ID, "sub-1"); err != nil {
		t.Fatal(err)
	}
	got, err := GetUserByOidcSub(ctx, db, "sub-1")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Username != "alice" {
		t.Fatalf("应按 sub 查到账号: %+v", got)
	}
	if got.OidcSub == nil || *got.OidcSub != "sub-1" {
		t.Fatalf("sub 应落库: %v", got.OidcSub)
	}
}

// 判据 5：角色变更返回受影响行数（0=用户不存在）。
func TestSetUserRoleReturnsAffectedRows(t *testing.T) {
	db, ctx := repoFixture(t)
	u := seedUser(t, db, "alice", "user")

	n, err := SetUserRole(ctx, db, u.ID, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("应影响 1 行: %d", n)
	}
	got, err := GetUserByUsername(ctx, db, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if got.Role != "admin" {
		t.Fatalf("角色应落库: %q", got.Role)
	}
	// 不存在的用户 ⇒ 0 行
	n, err = SetUserRole(ctx, db, 99999, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("用户不存在应返 0 行: %d", n)
	}
}

// 判据 6：admin 计数只算未停用的。
func TestCountAdminsExcludesDisabled(t *testing.T) {
	db, ctx := repoFixture(t)
	seedUser(t, db, "root", "admin")
	seedUser(t, db, "root2", "admin")
	seedUser(t, db, "bob", "user")

	n, err := CountAdmins(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("应有 2 个未停用 admin: %d", n)
	}
	// 停用一个 ⇒ 计数减一（最后一个 admin 不可降的守卫读的就是这个数）
	if err := db.Model(&model.User{}).Where("username = ?", "root2").
		Update("disabled_at", time.Now()).Error; err != nil {
		t.Fatal(err)
	}
	n, err = CountAdmins(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("停用后应剩 1 个: %d", n)
	}
}
