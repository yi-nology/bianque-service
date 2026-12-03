package finalize

// 批次五百四十五：终态会话的滞留环节行必须结算。
//
// 缺口本体：环节行的状态迁移写散落在 plan/flow/experts/recovery 四簇且**丢弃返回值**
// ——写一旦丢失（DB 抖动或编排 ctx 已死），环节行就永久停在 created/running 残留：
//   - 时间线永久「卡顿条」（会话已终态，环节还在跑）；
//   - 环节统计面永久污染；
//   - failed 环节计数**系统性偏低**——资源图谱与 needs_review 都按 failed 计数，
//     残留的 running 环节两头不靠（不算失败、也不算完成）。
//
// 取消路径早有同款兜底（批次二百一十五），成功/失败/超时三条终态路径缺同款 =
// 同族两处一种纪律一种没有。本用例钉的是**决策点**：终态收尾返回时，滞留环节行
// 必须已收口（failed），且结算真的发生时要留痕。

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// orphanFixture 造一条指定会话状态的会话 + 两条滞留环节行（created / running）。
func orphanFixture(t *testing.T, sessStatus string) (*gorm.DB, *stallCore) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.FinalizeOutbox{}, &model.CaseStep{}); err != nil {
		t.Fatal(err)
	}
	sess := &model.Session{SessionID: "sess-orphan", CaseID: "c1", Status: sessStatus}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	for i, st := range []string{"created", "running"} {
		row := &model.CaseStep{SessionID: sess.SessionID, CaseID: sess.CaseID,
			Seq: i + 1, AgentSlug: "k8sgpt", Status: st}
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	core := &stallCore{fakeCore: &fakeCore{
		comp: &fakeCompactor{}, queue: &fakeQueue{}, verif: &fakeVerifier{}, pub: &fakePublisher{},
	}}
	return db, core
}

// stepStatuses 读该会话的环节行状态集合。
func stepStatuses(t *testing.T, db *gorm.DB, sessionID string) map[string]int {
	t.Helper()
	out := map[string]int{}
	var rows []model.CaseStep
	if err := db.Where("session_id = ?", sessionID).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		out[r.Status]++
	}
	return out
}

// TestFinalizeSuccessSettlesOrphanSteps 成功收尾：滞留环节行必须收口，且会话因此
// 显性化为「结果存疑」（needs_review）——环节没收口意味着它到底跑没跑完不可知。
func TestFinalizeSuccessSettlesOrphanSteps(t *testing.T) {
	db, core := orphanFixture(t, model.SessionRunning)
	f := New(core)
	sess := &model.Session{SessionID: "sess-orphan", CaseID: "c1", Status: model.SessionRunning}

	status, ferr := f.FinalizeTaskSuccess(context.Background(), db, sess,
		&protocol.Report{Summary: "巡检完成"})
	if ferr != nil || status != model.SessionSucceeded {
		t.Fatalf("成功收尾应落 succeeded: status=%q err=%v", status, ferr)
	}
	got := stepStatuses(t, db, "sess-orphan")
	if got["failed"] != 2 || got["created"] != 0 || got["running"] != 0 {
		t.Fatalf("滞留环节行必须全部收口为 failed，实际 %v", got)
	}
	// 结算真的发生 ⇒ 留痕（不报警 ≠ 不留痕）。
	if !strings.Contains(strings.Join(core.warns, "\n"), "滞留环节") {
		t.Fatalf("结算滞留环节必须留痕，实际 warn=%v", core.warns)
	}
	// 环节没收口 ⇒ 结果存疑必须显性化（failed 环节计数口径）。
	var fresh model.Session
	if err := db.Where("session_id = ?", "sess-orphan").First(&fresh).Error; err != nil {
		t.Fatal(err)
	}
	if !fresh.NeedsReview {
		t.Fatal("有环节未收口时成功收尾必须置 needs_review（结果存疑）")
	}
}

// TestFinalizeErrorSettlesOrphanSteps 失败收尾：滞留环节行同样收口（否则失败会话的
// 环节面也永久卡着 running）。
func TestFinalizeErrorSettlesOrphanSteps(t *testing.T) {
	db, core := orphanFixture(t, model.SessionRunning)
	f := New(core)
	sess := &model.Session{SessionID: "sess-orphan", CaseID: "c1", Status: model.SessionRunning}

	status, _ := f.FinalizeTaskError(context.Background(), db, sess, context.DeadlineExceeded)
	if status != model.SessionFailed {
		t.Fatalf("失败收尾应落 failed，实际 %q", status)
	}
	got := stepStatuses(t, db, "sess-orphan")
	if got["failed"] != 2 || got["created"] != 0 || got["running"] != 0 {
		t.Fatalf("失败收尾也必须收口滞留环节行，实际 %v", got)
	}
}

// TestFinalizeTimedOutSettlesOrphanSteps 超时收尾：同款（超时是最常见的「环节没收口」
// 触发面——超窗瞬间在途环节直接停在 running）。
func TestFinalizeTimedOutSettlesOrphanSteps(t *testing.T) {
	db, core := orphanFixture(t, model.SessionRunning)
	f := New(core)
	sess := &model.Session{SessionID: "sess-orphan", CaseID: "c1", Status: model.SessionRunning}

	status, ferr := f.FinalizeTimedOut(context.Background(), db, sess, nil)
	if ferr != nil || status != model.SessionTimedOut {
		t.Fatalf("超时收尾应落 timed_out: status=%q err=%v", status, ferr)
	}
	got := stepStatuses(t, db, "sess-orphan")
	if got["failed"] != 2 || got["created"] != 0 || got["running"] != 0 {
		t.Fatalf("超时收尾也必须收口滞留环节行，实际 %v", got)
	}
}

// TestFinalizeCancelledSettlesOrphanStepsEvenWhenRaced 取消路径：会话迁移常由取消 API
// 先行落地（收尾面的条件迁移零行）——**零行也要结算**：否则取消路径的残留无人收拾。
func TestFinalizeCancelledSettlesOrphanStepsEvenWhenRaced(t *testing.T) {
	db, core := orphanFixture(t, model.SessionCancelled)
	f := New(core)
	sess := &model.Session{SessionID: "sess-orphan", CaseID: "c1", Status: model.SessionCancelled}

	f.FinalizeCancelled(db, sess, nil)
	got := stepStatuses(t, db, "sess-orphan")
	if got["failed"] != 2 || got["created"] != 0 || got["running"] != 0 {
		t.Fatalf("取消路径零行也必须收口滞留环节行，实际 %v", got)
	}
	var fresh model.Session
	if err := db.Where("session_id = ?", "sess-orphan").First(&fresh).Error; err != nil {
		t.Fatal(err)
	}
	if fresh.Status != model.SessionCancelled {
		t.Fatalf("库内终态应为 cancelled，实际 %q", fresh.Status)
	}
}
