package scheduler

// 终报覆写守卫测试（批次二百追加三）：取消/超时说明**追加**到此前轮有效报告尾部而非
// 覆写——35 字取消 stub 曾把 3500 字评估报告冲掉（215 实弹 sess-1007-gfmyq9fj，
// 多轮第 5 轮取消后报告卡只剩「会话已取消」）。首轮无报告=维持原 stub 语义不回归。

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func finalizeGuardFixture(t *testing.T) *Scheduler {
	t.Helper()
	s := New(Deps{DB: compactTestDB(t), Bus: eventbus.New()})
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

	s.finalizeCancelled(db, sess, nil)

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

	s.finalizeCancelled(db, sess, nil)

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

	if _, err := s.finalizeTimedOut(ctx, db, sess, nil); err != nil {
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
