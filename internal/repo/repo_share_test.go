package repo

// 只读分享（SessionShare）的行为判定（覆盖率补齐批次）：
//
// 钉的是**链接稳定性与撤销语义**：
//  1. UpsertActiveSessionShare：已有活跃分享**原样返回**（同一 token——重复点分享
//     不给新 token，链接稳定）；已撤销的分享被复活为**新 token** 且撤销标记清除；
//     无行才建行；
//  2. RevokeSessionShare 只撤销活跃行（幂等：重复撤销不报错）；已撤销行不被改写；
//  3. GetSessionShareByToken 只取活跃行——已撤销的 token 查不到。

import (
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// 判据 1：活跃分享原样返回（token 不变）；撤销后复活换新 token。
func TestUpsertActiveSessionShareKeepsTokenStable(t *testing.T) {
	db, ctx := repoFixture(t)

	first, err := UpsertActiveSessionShare(ctx, db, "s1", "tok-1", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if first.Token != "tok-1" {
		t.Fatalf("首次应建行并落 token: %+v", first)
	}
	// 已有活跃分享 ⇒ 原样返回（不给新 token）
	again, err := UpsertActiveSessionShare(ctx, db, "s1", "tok-2", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if again.Token != "tok-1" {
		t.Fatalf("活跃分享应原样返回（链接稳定）: %q", again.Token)
	}

	// 撤销后复活 ⇒ 换新 token 且清撤销标记
	if err := RevokeSessionShare(ctx, db, "s1"); err != nil {
		t.Fatal(err)
	}
	revived, err := UpsertActiveSessionShare(ctx, db, "s1", "tok-3", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if revived.Token != "tok-3" {
		t.Fatalf("撤销后复活应换新 token: %q", revived.Token)
	}
	if revived.RevokedAt != nil {
		t.Fatalf("复活应清除撤销标记: %v", revived.RevokedAt)
	}
	got, err := GetSessionShareByToken(ctx, db, "tok-3")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.SessionID != "s1" {
		t.Fatalf("新 token 应可查: %+v", got)
	}
}

// 判据 2：撤销只作用于活跃行且幂等。
func TestRevokeSessionShareIsIdempotent(t *testing.T) {
	db, ctx := repoFixture(t)
	if _, err := UpsertActiveSessionShare(ctx, db, "s1", "tok-1", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := RevokeSessionShare(ctx, db, "s1"); err != nil {
		t.Fatal(err)
	}
	if err := RevokeSessionShare(ctx, db, "s1"); err != nil {
		t.Fatalf("重复撤销应幂等成功: %v", err)
	}
	var row model.SessionShare
	if err := db.Where("session_id = ?", "s1").First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.RevokedAt == nil {
		t.Fatal("应已撤销")
	}
	firstRevoke := row.RevokedAt
	// 再次撤销不得改写撤销时刻（只作用于活跃行）
	time.Sleep(2 * time.Millisecond)
	if err := RevokeSessionShare(ctx, db, "s1"); err != nil {
		t.Fatal(err)
	}
	if err := db.Where("session_id = ?", "s1").First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if !row.RevokedAt.Equal(*firstRevoke) {
		t.Fatalf("已撤销行的撤销时刻不得被改写: %v → %v", firstRevoke, row.RevokedAt)
	}
}

// 判据 3：按 token 只取活跃行；已撤销/不存在都查不到。
func TestGetSessionShareByTokenOnlyActive(t *testing.T) {
	db, ctx := repoFixture(t)
	if _, err := UpsertActiveSessionShare(ctx, db, "s1", "tok-1", "alice"); err != nil {
		t.Fatal(err)
	}
	got, err := GetSessionShareByToken(ctx, db, "tok-1")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.SessionID != "s1" {
		t.Fatalf("活跃分享应可查: %+v", got)
	}
	if err := RevokeSessionShare(ctx, db, "s1"); err != nil {
		t.Fatal(err)
	}
	if _, err := GetSessionShareByToken(ctx, db, "tok-1"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("已撤销 token 应查不到: %v", err)
	}
}
