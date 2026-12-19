package repo

// 个人偏好存取判据（0.20）：无记录=零值、覆盖写、空身份拒绝。

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func openPrefRepoDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.UserPref{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestUserPrefRepoRoundTrip(t *testing.T) {
	ctx := context.Background()
	db := openPrefRepoDB(t)
	if p, err := GetUserPref(ctx, db, "alice"); err != nil || p != nil {
		t.Fatalf("无记录应 (nil,nil): %+v err=%v", p, err)
	}
	if p, err := GetUserPref(ctx, db, ""); err != nil || p != nil {
		t.Fatalf("空身份应 (nil,nil): %+v err=%v", p, err)
	}
	if err := UpsertUserPref(ctx, db, &model.UserPref{Username: "alice", CustomRules: "规则A", Thinking: "on", SteerOnSend: true}); err != nil {
		t.Fatalf("首写: %v", err)
	}
	got, err := GetUserPref(ctx, db, "alice")
	if err != nil || got == nil || got.CustomRules != "规则A" || got.Thinking != "on" || !got.SteerOnSend {
		t.Fatalf("读回不符: %+v err=%v", got, err)
	}
	if err := UpsertUserPref(ctx, db, &model.UserPref{Username: "alice", CustomRules: "规则B", PolicyMode: "plan"}); err != nil {
		t.Fatalf("覆盖写: %v", err)
	}
	got, err = GetUserPref(ctx, db, "alice")
	if err != nil || got.CustomRules != "规则B" || got.PolicyMode != "plan" || got.Thinking != "" || got.SteerOnSend {
		t.Fatalf("覆盖写读回不符（steer_on_send 应随覆盖写回 false）: %+v err=%v", got, err)
	}
	if err := UpsertUserPref(ctx, db, &model.UserPref{}); err == nil {
		t.Fatal("空身份应拒绝")
	}
	if err := UpsertUserPref(ctx, db, nil); err == nil {
		t.Fatal("nil 应拒绝")
	}
}
