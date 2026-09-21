package repo

// SetSessionPendingInput 接管覆写单测：running 状态守卫（非 running 零行）、覆写语义（非追加）。

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestSetSessionPendingInput(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}, &model.SessionTarget{}, &model.SessionInput{}, &model.SessionTarget{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := db.Create(&model.Session{SessionID: "s1", Status: "running", PendingInput: "旧排队"}).Error; err != nil {
		t.Fatal(err)
	}
	ok, err := SetSessionPendingInput(ctx, db, "s1", "新指令")
	if err != nil || !ok {
		t.Fatalf("running 会话应覆写成功: ok=%v err=%v", ok, err)
	}
	var got model.Session
	if err := db.Where("session_id = ?", "s1").First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.PendingInput != "新指令" {
		t.Fatalf("应为覆写而非追加, got %q", got.PendingInput)
	}
	if err := db.Model(&model.Session{}).Where("session_id = ?", "s1").Update("status", "succeeded").Error; err != nil {
		t.Fatal(err)
	}
	if ok, err := SetSessionPendingInput(ctx, db, "s1", "迟到的指令"); err != nil || ok {
		t.Fatalf("非 running 应零行: ok=%v err=%v", ok, err)
	}
}
