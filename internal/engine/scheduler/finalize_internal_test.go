package scheduler

// 终报覆写守卫测试（批次二百追加三）：取消/超时说明**追加**到此前轮有效报告尾部而非
// 覆写——35 字取消 stub 曾把 3500 字评估报告冲掉（215 实弹 sess-1007-gfmyq9fj，
// 多轮第 5 轮取消后报告卡只剩「会话已取消」）。首轮无报告=维持原 stub 语义不回归。

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"

	"github.com/yi-nology/agent-harness/eventbus"
	"github.com/yi-nology/agent-harness/protocol"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func finalizeGuardFixture(t *testing.T) *Scheduler {
	t.Helper()
	s := New(contract.Deps{DB: compactTestDB(t), Bus: eventbus.New()})
	if s.d().DB == nil {
		t.Fatal("fixture DB 未装配")
	}
	return s
}

func TestFinalizeCancelledAppendsNotOverwrites(t *testing.T) {
	s := finalizeGuardFixture(t)
	db := s.d().DB
	ctx := context.Background()
	sess := &model.Session{SessionID: "sess-guard-1", CaseID: "case-guard-1", Entry: "incident",
		Host: "localhost", Status: "running", FinalReport: "## 评估报告\n\n有条件可行，分 6 步走。"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}

	s.finalize().FinalizeCancelled(db, sess, nil)

	got, err := repo.GetSession(ctx, db, sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != model.SessionCancelled {
		t.Fatalf("终态应 cancelled: %s", got.Status)
	}
	// 此前轮有效报告保留在报告卡头部，取消说明追加在后
	if !strings.HasPrefix(got.FinalReport, "## 评估报告") {
		t.Fatalf("有效报告应保留，实报: %s", got.FinalReport)
	}
	if !strings.Contains(got.FinalReport, "会话已取消") {
		t.Fatalf("取消说明应追加: %s", got.FinalReport)
	}
}

func TestFinalizeCancelledFirstRoundKeepsStub(t *testing.T) {
	s := finalizeGuardFixture(t)
	db := s.d().DB
	sess := &model.Session{SessionID: "sess-guard-2", CaseID: "case-guard-2", Entry: "incident",
		Host: "localhost", Status: "running"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}

	s.finalize().FinalizeCancelled(db, sess, nil)

	got, err := repo.GetSession(context.Background(), db, sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	// 首轮无报告：取消 stub 语义不回归（既有用例 TestCancelXxx 依赖）
	if !strings.HasPrefix(got.FinalReport, "## 会话已取消") {
		t.Fatalf("无先前报告应维持取消 stub, got: %s", got.FinalReport)
	}
}

func TestFinalizeTimedOutAppendsNotOverwrites(t *testing.T) {
	s := finalizeGuardFixture(t)
	db := s.d().DB
	ctx := context.Background()
	sess := &model.Session{SessionID: "sess-guard-3", CaseID: "case-guard-3", Entry: "incident",
		Host: "localhost", Status: "running", FinalReport: "## 上一轮结论\n\n负载定位于 stress 进程。"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}

	if _, err := s.finalize().FinalizeTimedOut(ctx, db, sess, nil); err != nil {
		t.Fatalf("finalizeTimedOut: %v", err)
	}

	got, err := repo.GetSession(ctx, db, sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got.FinalReport, "## 上一轮结论") {
		t.Fatalf("有效报告应保留，实报: %s", got.FinalReport)
	}
	if !strings.Contains(got.FinalReport, "会话已超时") {
		t.Fatalf("超时说明应追加: %s", got.FinalReport)
	}
}

// ── 批次二百一十五：取消路径环节行防残留（sess-1007-xc3h88ps 实弹）──

// FinalizeStepReport 在编排 ctx 已死（用户取消）时仍须落行：中断路径 RunAgentStep 返回
// 占位报告 err=nil，流程照常收口——原 ctx 下 TransitionStep/SetStepReport 静默 0 行，
// 事件照发，环节行滞留 running 与「已完成」事件矛盾。
func TestFinalizeStepReportDeadCtxStillTransitions(t *testing.T) {
	s := finalizeGuardFixture(t)
	db := s.d().DB
	sess := &model.Session{SessionID: "sess-guard-4", CaseID: "case-guard-4", Entry: "incident",
		Host: "localhost", Status: "running"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		AgentSlug: "platform/generalist", StepType: "readonly", Depth: 1, Status: contract.StepRunning}
	if err := db.Create(step).Error; err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // 模拟用户取消后的编排 ctx
	s.flow().FinalizeStepReport(ctx, sess, step.ID, "platform/generalist",
		&protocol.Report{AgentName: "通用顾问Agent", Summary: "中断占位"}, map[string]any{"confidence": "low"})

	var got model.CaseStep
	if err := db.First(&got, step.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.Status != contract.StepSucceeded {
		t.Fatalf("ctx 已死收口仍应迁移行终态: %s", got.Status)
	}
	if len(got.ReportJSON) == 0 {
		t.Fatal("占位报告应随收口落库")
	}
}

// finalizeCancelled 兜底收敛残留 running 环节行：会话落 cancelled 终态后仍 running 的
// 环节行只能是孤儿（未知路径漏网），滞留会永久污染环节统计面。
func TestFinalizeCancelledSettlesRunningSteps(t *testing.T) {
	s := finalizeGuardFixture(t)
	db := s.d().DB
	sess := &model.Session{SessionID: "sess-guard-5", CaseID: "case-guard-5", Entry: "incident",
		Host: "localhost", Status: "running"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	parent := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		AgentSlug: "platform/generalist", StepType: "readonly", Depth: 1, Status: contract.StepRunning}
	if err := db.Create(parent).Error; err != nil {
		t.Fatal(err)
	}
	child := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		AgentSlug: "platform/generalist", StepType: "readonly", Depth: 2, Status: contract.StepRunning,
		ParentStepID: &parent.ID}
	if err := db.Create(child).Error; err != nil {
		t.Fatal(err)
	}
	done := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		AgentSlug: "platform/generalist", StepType: "readonly", Depth: 1, Status: contract.StepSucceeded}
	if err := db.Create(done).Error; err != nil {
		t.Fatal(err)
	}

	s.finalize().FinalizeCancelled(db, sess, nil)

	var gotParent, gotChild, gotDone model.CaseStep
	if err := db.First(&gotParent, parent.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&gotChild, child.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&gotDone, done.ID).Error; err != nil {
		t.Fatal(err)
	}
	if gotParent.Status != "failed" {
		t.Fatalf("残留 running 母环节应收 failed: %s", gotParent.Status)
	}
	if gotChild.Status != "failed" {
		t.Fatalf("残留 running 子环节应收 failed: %s", gotChild.Status)
	}
	if gotDone.Status != contract.StepSucceeded {
		t.Fatalf("已终态环节不得被兜底改写: %s", gotDone.Status)
	}
}
