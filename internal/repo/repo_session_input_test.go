package repo

// 真队列 repo 语义回归（P1-1/P2-3）：准入/消费/结算/接管/置顶/移除。

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func queueFixture(t *testing.T) (*gorm.DB, context.Context) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Session{SessionID: "s1", Status: model.SessionRunning}).Error; err != nil {
		t.Fatal(err)
	}
	return db, context.Background()
}

func TestConsumeSessionInputsJoinsAndSettles(t *testing.T) {
	db, ctx := queueFixture(t)
	for _, c := range []string{"第一句", "第二句", "第三句"} {
		if err := AdmitSessionInput(ctx, db, &model.SessionInput{SessionID: "s1", Content: c}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ConsumeSessionInputs(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	// 拼接序=准入序（id ASC），`\n` 连接与旧伪队列同语义。
	if got != "第一句\n第二句\n第三句" {
		t.Fatalf("消费应按准入序拼接, got %q", got)
	}
	rows, _ := ListAdmittedInputs(ctx, db, "s1")
	if len(rows) != 0 {
		t.Fatalf("消费后应无 admitted 残留, got %d", len(rows))
	}
	// 空队列二次消费安全。
	if got, _ := ConsumeSessionInputs(ctx, db, "s1"); got != "" {
		t.Fatalf("空队列消费应返回空, got %q", got)
	}
}

func TestSettleSessionInputs(t *testing.T) {
	db, ctx := queueFixture(t)
	for _, c := range []string{"a", "b"} {
		_ = AdmitSessionInput(ctx, db, &model.SessionInput{SessionID: "s1", Content: c})
	}
	n, err := SettleSessionInputs(ctx, db, "s1", InputCancelled, InputReasonCancelledByUser)
	if err != nil || n != 2 {
		t.Fatalf("应结算 2 条, got %d err=%v", n, err)
	}
	if n, _ := SettleSessionInputs(ctx, db, "s1", InputCancelled, InputReasonCancelledByUser); n != 0 {
		t.Fatalf("重复结算应 0 条, got %d", n)
	}
}

func TestTakeoverSessionInput(t *testing.T) {
	db, ctx := queueFixture(t)
	_ = AdmitSessionInput(ctx, db, &model.SessionInput{SessionID: "s1", Content: "旧的"})
	ok, err := TakeoverSessionInput(ctx, db, "s1", "接管句", "alice")
	if err != nil || !ok {
		t.Fatalf("running 会话接管应命中, ok=%v err=%v", ok, err)
	}
	rows, _ := ListAdmittedInputs(ctx, db, "s1")
	if len(rows) != 1 || rows[0].Content != "接管句" || !rows[0].Takeover || rows[0].Author != "alice" {
		t.Fatalf("接管后应仅剩接管条目（含作者）, got %+v", rows)
	}
	// 旧条目落 taken_over，可溯源。
	var old model.SessionInput
	db.Where("content = ?", "旧的").First(&old)
	if old.Status != InputDiscarded || old.Reason != InputReasonTakenOver {
		t.Fatalf("被顶条目应 taken_over, got %+v", old)
	}
	// 非 running 会话接管零行。
	db.Model(&model.Session{}).Where("session_id = ?", "s1").Update("status", model.SessionSucceeded)
	if ok, _ := TakeoverSessionInput(ctx, db, "s1", "x", ""); ok {
		t.Fatal("终态会话接管应零行")
	}
}

func TestPromoteAndDiscardSessionInput(t *testing.T) {
	db, ctx := queueFixture(t)
	_ = AdmitSessionInput(ctx, db, &model.SessionInput{SessionID: "s1", Content: "第一条"})
	_ = AdmitSessionInput(ctx, db, &model.SessionInput{SessionID: "s1", Content: "第二条", Author: "bob"})
	rows, _ := ListAdmittedInputs(ctx, db, "s1")

	// 移除：仅命中一条。
	content, ok, err := DiscardSessionInput(ctx, db, "s1", rows[0].ID)
	if err != nil || !ok || content != "第一条" {
		t.Fatalf("移除应命中并回内容, ok=%v content=%q err=%v", ok, content, err)
	}
	if _, ok, _ := DiscardSessionInput(ctx, db, "s1", rows[0].ID); ok {
		t.Fatal("重复移除应零行")
	}

	// 置顶：剩余条目翻接管，其余结算 taken_over；原始作者随 promoted 条目返回。
	content, author, ok, err := PromoteSessionInput(ctx, db, "s1", rows[1].ID)
	if err != nil || !ok || content != "第二条" || author != "bob" {
		t.Fatalf("置顶应命中并回原作者, ok=%v content=%q author=%q err=%v", ok, content, author, err)
	}
	after, _ := ListAdmittedInputs(ctx, db, "s1")
	if len(after) != 1 || !after[0].Takeover || !strings.HasPrefix(after[0].Content, "第二条") {
		t.Fatalf("置顶后应仅剩接管条目, got %+v", after)
	}
}

func TestUpdateSessionInput(t *testing.T) {
	db, ctx := queueFixture(t)
	_ = AdmitSessionInput(ctx, db, &model.SessionInput{SessionID: "s1", Content: "旧文本"})
	rows, _ := ListAdmittedInputs(ctx, db, "s1")

	ok, err := UpdateSessionInput(ctx, db, "s1", rows[0].ID, "新文本")
	if err != nil || !ok {
		t.Fatalf("编辑应命中, ok=%v err=%v", ok, err)
	}
	after, _ := ListAdmittedInputs(ctx, db, "s1")
	if len(after) != 1 || after[0].Content != "新文本" {
		t.Fatalf("编辑后内容应更新, got %+v", after)
	}
	// 已移除条目不可编辑（only admitted）。
	if _, _, derr := DiscardSessionInput(ctx, db, "s1", rows[0].ID); derr != nil {
		t.Fatal(derr)
	}
	if ok, _ := UpdateSessionInput(ctx, db, "s1", rows[0].ID, "又改"); ok {
		t.Fatal("已移除条目编辑应零行")
	}
	// 跨会话不命中（会话隔离判据）。
	if ok, _ := UpdateSessionInput(ctx, db, "s2", rows[0].ID, "x"); ok {
		t.Fatal("跨会话编辑应零行")
	}
}
