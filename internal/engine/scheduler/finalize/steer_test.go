package finalize

// kernel steer.Run 收编后的接管收尾单测（M1d，issue #205 写序纪律 + 队列感知裁决）：
// - 队列非空 = 回迁臂：running→created 命中才写摘要（首部=宿主 Header+未完环节注记）；
// - 队列空 = 失败臂：running→failed + 宿主失败文案（不开空轮）；
// - 零行 = 他路已接手：不写报告不发事件（输家静默）。

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/yi-nology/goagent-kernel/protocol"
)

func steerFixture(t *testing.T) (*gorm.DB, *Finalizer, string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}, &model.CaseStep{}, &model.SessionInput{}); err != nil {
		t.Fatal(err)
	}
	f := New(&fakeCore{queue: &fakeQueue{}, pub: &fakePublisher{}})
	sid := "sess-steer-m1d"
	if err := db.Create(&model.Session{SessionID: sid, CaseID: "c1", Status: model.SessionRunning, Creator: "alice"}).Error; err != nil {
		t.Fatal(err)
	}
	return db, f, sid
}

func seedSteerStep(t *testing.T, db *gorm.DB, sid, agent, status, summary string) {
	t.Helper()
	rep, _ := json.Marshal(protocol.Report{Summary: summary})
	step := &model.CaseStep{SessionID: sid, CaseID: "c1", Seq: 1,
		AgentSlug: agent, StepType: "diagnose", Status: status, ReportJSON: rep}
	if err := db.Create(step).Error; err != nil {
		t.Fatal(err)
	}
}

// TestFinalizeSteeredResumeArm queue non-empty -> created + summary report.
func TestFinalizeSteeredResumeArm(t *testing.T) {
	db, f, sid := steerFixture(t)
	seedSteerStep(t, db, sid, "specialists/diag", "succeeded", "发现内存占用 95%")
	if err := db.Create(&model.SessionInput{SessionID: sid, Status: "admitted", Content: "接管指令"}).Error; err != nil {
		t.Fatal(err)
	}
	sess := &model.Session{SessionID: sid, CaseID: "c1", Status: model.SessionRunning}
	got, err := f.FinalizeSteered(context.Background(), db, sess)
	if err != nil {
		t.Fatalf("finalize: %v", err)
	}
	if got != model.SessionCreated {
		t.Fatalf("want created, got %q", got)
	}
	var row model.Session
	db.Where("session_id = ?", sid).First(&row)
	if row.Status != model.SessionCreated {
		t.Fatalf("db status want created, got %s", row.Status)
	}
	if !strings.Contains(row.FinalReport, steerHeader) ||
		!strings.Contains(row.FinalReport, "发现内存占用 95%") {
		t.Fatalf("report should carry header + succeeded-step summary: %s", row.FinalReport)
	}
	if strings.Contains(row.FinalReport, "失败环节不应出现") {
		t.Fatal("failed steps must not appear")
	}
}

// TestFinalizeSteeredFailArm queue empty -> failed + fail text (no empty turn).
func TestFinalizeSteeredFailArm(t *testing.T) {
	db, f, sid := steerFixture(t)
	seedSteerStep(t, db, sid, "specialists/diag", "succeeded", "x")
	sess := &model.Session{SessionID: sid, CaseID: "c1", Status: model.SessionRunning}
	got, err := f.FinalizeSteered(context.Background(), db, sess)
	if err != nil {
		t.Fatalf("finalize: %v", err)
	}
	if got != model.SessionFailed {
		t.Fatalf("want failed, got %q", got)
	}
	var row model.Session
	db.Where("session_id = ?", sid).First(&row)
	if row.Status != model.SessionFailed || !strings.Contains(row.FinalReport, "接管后无可续跑条目") {
		t.Fatalf("want failed + fail text, got %s / %s", row.Status, row.FinalReport)
	}
}

// TestFinalizeSteeredLoserSilent 0-row migration = loser silent (no report write).
func TestFinalizeSteeredLoserSilent(t *testing.T) {
	db, f, sid := steerFixture(t)
	// session already terminal -> migration misses -> nothing written
	if err := db.Model(&model.Session{}).Where("session_id = ?", sid).
		UpdateColumn("status", "succeeded").Error; err != nil {
		t.Fatal(err)
	}
	sess := &model.Session{SessionID: sid, CaseID: "c1", Status: model.SessionRunning}
	got, err := f.FinalizeSteered(context.Background(), db, sess)
	if err != nil {
		t.Fatalf("finalize: %v", err)
	}
	if got != "" {
		t.Fatalf("loser must return empty, got %q", got)
	}
	var row model.Session
	db.Where("session_id = ?", sid).First(&row)
	if row.Status != "succeeded" || row.FinalReport != "" {
		t.Fatalf("loser must not write: status=%s report=%q", row.Status, row.FinalReport)
	}
}

// TestFinalizeTaskErrorTakeoverReadsQueueWithDetachedCtx 回归（2026-12-05 生产实弹）：
// 引导（队列条目 steer）触发 ErrSteered 后，中断错误进入错误收尾臂；若队列读仍用
// 已取消的编排 ctx，GORM 直接中止 ⇒ 误判队列为空 ⇒ 会话 failed 且接管条目被
// abandoned（用户看到「引导后会话反而失败」）。错误收尾臂必须与成功臂一样用
// detached ctx 读队列，看到排队条目就走回迁臂（created + 摘要）。
func TestFinalizeTaskErrorTakeoverReadsQueueWithDetachedCtx(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}, &model.CaseStep{}, &model.SessionInput{}); err != nil {
		t.Fatal(err)
	}
	sid := "sess-steer-cancelctx"
	if err := db.Create(&model.Session{SessionID: sid, CaseID: "c1", Status: model.SessionRunning, Creator: "alice"}).Error; err != nil {
		t.Fatal(err)
	}
	seedSteerStep(t, db, sid, "specialists/diag", "interrupted", "执行到一半被新指令接管")
	// 真队列行（FinalizeSteered 的 HasQueue 读 DB）+ fake 队列快照（错误收尾臂的
	// Decide 读 f.Queue）双源都要有：缺 DB 行会走空队列失败臂，用例就测不到 ctx 丢了。
	if err := db.Create(&model.SessionInput{SessionID: sid, Status: "admitted", Takeover: true, Content: "引导指令"}).Error; err != nil {
		t.Fatal(err)
	}
	q := &fakeQueue{rows: []model.SessionInput{{SessionID: sid, Status: "admitted", Takeover: true, Content: "引导指令"}}}
	f := New(&fakeCore{queue: q, pub: &fakePublisher{}})

	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(contract.ErrSteered) // 生产形态：CancelCause 先落地，编排 err 后到收尾
	sess := &model.Session{SessionID: sid, CaseID: "c1", Status: model.SessionRunning}
	got, ferr := f.FinalizeTaskError(ctx, db, sess, errors.New("方案环节失败: 创建环节失败: context canceled"))
	if ferr != nil {
		t.Fatalf("finalize: %v", ferr)
	}
	if got != model.SessionCreated {
		t.Fatalf("want created（接管续跑臂）, got %q", got)
	}
	var after model.Session
	if err := db.First(&after, "session_id = ?", sid).Error; err != nil {
		t.Fatal(err)
	}
	if after.Status != model.SessionCreated {
		t.Fatalf("session status want created, got %q", after.Status)
	}
}
