package finalize

// 取消类失败（单轮 token 预算耗尽）必须把终态写出去：ActionFailed 臂曾直接用编排 ctx
// 写库——而走到该臂的常见原因恰恰是「ctx 已被取消」，GORM 中止查询且错误被 `_ =` 丢弃
// ⇒ 会话滞留 running、turn/session 终态事件全丢。
//
// 2026-12-04 43 实弹复现：turn_token_budget 达线取消后 4 分钟会话仍 running；
// 本用例钉住「取消 ctx 下仍落 failed + 报告带原因 + 终态事件一条」。

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

func TestFinalizeErrorWritesTerminalWhenCtxCancelled(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.FinalizeOutbox{}, &model.CaseStep{}, &model.Event{}); err != nil {
		t.Fatal(err)
	}
	sess := &model.Session{SessionID: "s-cancel", CaseID: "c-cancel", Status: model.SessionRunning}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}

	core := &fakeCore{comp: &fakeCompactor{}, queue: &fakeQueue{}, verif: &fakeVerifier{},
		pub: &outboxFailPub{db: db}}
	f := New(core)

	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(fmt.Errorf("%w（本轮已用 160088 token ≥ 预算 150000）", contract.ErrTurnTokenBudget))

	status, _ := f.FinalizeTaskError(ctx, db, sess, context.Canceled)
	if status != model.SessionFailed {
		t.Fatalf("取消类失败应收敛 failed，实得 %q", status)
	}

	var got model.Session
	if err := db.Where("session_id = ?", "s-cancel").First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.Status != model.SessionFailed {
		t.Fatalf("终态必须落库（不能因 ctx 已取消而静默 0 行），实得 %q", got.Status)
	}
	if !strings.Contains(got.FinalReport, "单轮 token 预算耗尽") || !strings.Contains(got.FinalReport, "160088") {
		t.Fatalf("失败报告应带预算原因与已用量，实得: %q", got.FinalReport)
	}

	var evN int64
	db.Model(&model.Event{}).Where("type = ?", eventbus.EventSessionFinished).Count(&evN)
	if evN != 1 {
		t.Fatalf("终态事件应恰好 1 条，实得 %d", evN)
	}
}
