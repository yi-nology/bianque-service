package repo

// 状态机显式化 + 输入单源化 + 认领 EXISTS 的 repo 语义回归（2026-10-03 会话平面审计）。

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func transitionFixture(t *testing.T) (*gorm.DB, context.Context) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}, &model.Event{}); err != nil {
		t.Fatal(err)
	}
	return db, context.Background()
}

func mkSession(t *testing.T, db *gorm.DB, sessionID, status string) {
	t.Helper()
	if err := db.Create(&model.Session{SessionID: sessionID, Status: status}).Error; err != nil {
		t.Fatal(err)
	}
}

func TestTransitionSessionStatusWhitelist(t *testing.T) {
	db, ctx := transitionFixture(t)
	mkSession(t, db, "s1", model.SessionRunning)

	// 白名单内迁移命中。
	if ok, err := TransitionSessionStatus(ctx, db, "s1", model.SessionSucceeded, model.SessionRunning); err != nil || !ok {
		t.Fatalf("running→succeeded 应命中: ok=%v err=%v", ok, err)
	}
	// 白名单外迁移响亮报错（终态→终态不存在）。
	if _, err := TransitionSessionStatus(ctx, db, "s1", model.SessionFailed, model.SessionSucceeded); err == nil {
		t.Fatal("succeeded→failed 应被白名单拒绝并报错")
	}
	// 多前置态（终态续跑族）。
	mkSession(t, db, "s2", model.SessionFailed)
	ok, err := TransitionSessionStatus(ctx, db, "s2", model.SessionCreated,
		model.SessionSucceeded, model.SessionFailed, model.SessionCancelled)
	if err != nil || !ok {
		t.Fatalf("failed→created 应命中: ok=%v err=%v", ok, err)
	}
	// 不限前置（froms 空）= 恢复循环强收敛语义，放行。
	mkSession(t, db, "s3", model.SessionRunning)
	if ok, err := TransitionSessionStatus(ctx, db, "s3", model.SessionFailed); err != nil || !ok {
		t.Fatalf("不限前置强收敛应命中: ok=%v err=%v", ok, err)
	}
}

func TestReopenTerminalSession(t *testing.T) {
	db, ctx := transitionFixture(t)
	mkSession(t, db, "s1", model.SessionFailed)
	if err := db.Model(&model.Session{}).Where("session_id = ?", "s1").Update("owner", "inst-a").Error; err != nil {
		t.Fatal(err)
	}
	ok, err := ReopenTerminalSession(ctx, db, "s1")
	if err != nil || !ok {
		t.Fatalf("failed 续跑重开应命中: ok=%v err=%v", ok, err)
	}
	got, _ := GetSession(ctx, db, "s1")
	if got.Status != model.SessionCreated || got.Owner != "" {
		t.Fatalf("重开应 created+清 owner, got %s owner=%q", got.Status, got.Owner)
	}
	// timed_out 不在重开白名单（超时产出存疑须人工复核）。
	mkSession(t, db, "s2", model.SessionTimedOut)
	if ok, _ := ReopenTerminalSession(ctx, db, "s2"); ok {
		t.Fatal("timed_out 不可直接重开")
	}
}

func TestMigratePendingInputLegacy(t *testing.T) {
	db, ctx := transitionFixture(t)
	// 三种存量形态：created 带列文（无队列行）→ 补准入；running 带列文但已有 admitted 行
	//（接管双写残留）→ 只清列；timed_out 带列文 → 补准入（收尾/恢复路径自然结算）。
	mkSession(t, db, "s1", model.SessionCreated)
	mkSession(t, db, "s2", model.SessionRunning)
	mkSession(t, db, "s3", model.SessionTimedOut)
	for _, s := range []struct{ id, text string }{
		{"s1", "存量首输入"}, {"s2", "被双写的旧列"}, {"s3", "超时会话遗留"},
	} {
		if err := db.Model(&model.Session{}).Where("session_id = ?", s.id).
			Update("pending_input", s.text).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := AdmitSessionInput(ctx, db, &model.SessionInput{SessionID: "s2", Content: "接管行已在队列"}); err != nil {
		t.Fatal(err)
	}
	n, err := MigratePendingInputLegacy(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Fatalf("应迁移 3 个会话, got %d", n)
	}
	// 幂等：二次运行为零。
	if n2, _ := MigratePendingInputLegacy(ctx, db); n2 != 0 {
		t.Fatalf("迁移应幂等, 二次迁移 %d", n2)
	}
	var rows []model.SessionInput
	db.Where("session_id IN ?", []string{"s1", "s2", "s3"}).Order("id ASC").Find(&rows)
	// s1/s3 补准入；s2 只清列（接管行不重复）。
	if len(rows) != 3 {
		t.Fatalf("应恰 3 行（s1/s2 原有/s3）, got %d", len(rows))
	}
	for _, r := range rows {
		if r.SessionID == "s2" && r.Content != "接管行已在队列" {
			t.Fatalf("s2 不应重复准入, got %q", r.Content)
		}
	}
	var left []model.Session
	db.Where("pending_input <> ''").Find(&left)
	if len(left) != 0 {
		t.Fatalf("迁移后列应全空, 残留 %d", len(left))
	}
}

func TestClaimPendingSessionsRequiresAdmittedInput(t *testing.T) {
	db, ctx := transitionFixture(t)
	// 有工（created + admitted）认领；无工（created 无队列行）不认领——空轮不变式。
	mkSession(t, db, "has-work", model.SessionCreated)
	mkSession(t, db, "no-work", model.SessionCreated)
	if err := AdmitSessionInput(ctx, db, &model.SessionInput{SessionID: "has-work", Content: "干活"}); err != nil {
		t.Fatal(err)
	}
	claimed, err := ClaimPendingSessions(ctx, db, "inst-1", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(claimed) != 1 || claimed[0].SessionID != "has-work" {
		t.Fatalf("应只认领有工会话, got %+v", claimed)
	}
	// 认领打 owner 后，他副本不可再认领。
	claimed2, _ := ClaimPendingSessions(ctx, db, "inst-2", 10)
	if len(claimed2) != 0 {
		t.Fatalf("他副本不应重复认领, got %+v", claimed2)
	}
	// 本副本重认领（崩溃重入语义）仍命中。
	claimed3, _ := ClaimPendingSessions(ctx, db, "inst-1", 10)
	if len(claimed3) != 1 {
		t.Fatal("本副本应可重认领自己的 created 会话")
	}
}

func TestPruneOldEventsBatches(t *testing.T) {
	db, ctx := transitionFixture(t)
	for i := 0; i < 7; i++ {
		if err := InsertEvent(ctx, db, &model.Event{SessionID: "s1", Type: "x", Payload: MustPayload(nil)}); err != nil {
			t.Fatal(err)
		}
	}
	// 窗口外全清（3+3+1 两批收敛）。
	n, err := PruneOldEvents(ctx, db, time.Now().Add(time.Hour), 3)
	if err != nil {
		t.Fatal(err)
	}
	if n != 7 {
		t.Fatalf("应清 7 条, got %d", n)
	}
	var cnt int64
	db.Model(&model.Event{}).Count(&cnt)
	if cnt != 0 {
		t.Fatalf("清后应空表, got %d", cnt)
	}
}
