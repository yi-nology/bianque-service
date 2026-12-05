package session

// 队列「编辑并引导」竞态（2026-12-05 UI 实弹）：轮末点保存并引导，内容已更新、
// 条目被下一轮消费 ⇒ Promote 命中 0 行返回 409，但用户意图已达成。服务层应按
// 「条目已不在排队」吸收该错误，而不是把 409 抛给前端。

import (
	"context"
	"errors"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func queueEditTestDB(t *testing.T) (*SessionSvc, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}); err != nil {
		t.Fatal(err)
	}
	return NewSessionSvc(db, scheduler.New(scheduler.Deps{DB: db, Bus: eventbus.New()}), nil), db
}

// TestQueueEditSteerAbsorbsConsumedRace 条目已被消费 ⇒ 引导错误被吸收（nil）。
func TestQueueEditSteerAbsorbsConsumedRace(t *testing.T) {
	svc, db := queueEditTestDB(t)
	ctx := context.Background()
	row := &model.SessionInput{SessionID: "s1", Status: "consumed", Content: "旧内容"}
	if err := db.Create(row).Error; err != nil {
		t.Fatal(err)
	}
	perr := errors.New("条目不可执行（已消费/已移除，或会话不在编排中）")
	if err := svc.steerEditedConsumedOrError(ctx, "s1", row.ID, perr); err != nil {
		t.Fatalf("条目已消费应吸收 409，实得 %v", err)
	}
}

// TestQueueEditSteerKeepsErrorWhenStillQueued 条目仍在排队（真冲突）⇒ 原错误上抛。
func TestQueueEditSteerKeepsErrorWhenStillQueued(t *testing.T) {
	svc, db := queueEditTestDB(t)
	ctx := context.Background()
	row := &model.SessionInput{SessionID: "s1", Status: "admitted", Content: "排队内容"}
	if err := db.Create(row).Error; err != nil {
		t.Fatal(err)
	}
	perr := errors.New("条目不可执行（已消费/已移除，或会话不在编排中）")
	if err := svc.steerEditedConsumedOrError(ctx, "s1", row.ID, perr); err == nil {
		t.Fatal("条目仍在排队时应保留原错误")
	}
}

// TestQueueEditSteerHappyPath 运行中会话：编辑+引导成功，条目翻转为 takeover。
func TestQueueEditSteerHappyPath(t *testing.T) {
	svc, db := queueEditTestDB(t)
	ctx := context.Background()
	if err := db.Create(&model.Session{SessionID: "s2", CaseID: "c2", Status: model.SessionRunning, Creator: "alice"}).Error; err != nil {
		t.Fatal(err)
	}
	row := &model.SessionInput{SessionID: "s2", Status: "admitted", Content: "旧内容"}
	if err := db.Create(row).Error; err != nil {
		t.Fatal(err)
	}
	rows, err := svc.QueueEdit(ctx, "s2", row.ID, "新内容（引导）", true)
	if err != nil {
		t.Fatalf("运行中引导不应报错: %v", err)
	}
	if len(rows) != 1 || rows[0].Content != "新内容（引导）" || !rows[0].Takeover {
		t.Fatalf("引导后队列应保留编辑内容且 takeover=true：%+v", rows)
	}
}
