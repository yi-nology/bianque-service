package repo

// 终态事件 Outbox 的存储侧判据（kernel `reconcile.FinalizeStore` #272 收编，批 596）：
//
//   - 原子性：终态 CAS 与 Outbox 行**同一事务**——Outbox 写失败 ⇒ 状态迁移回滚
//     （会话留在 running，恢复循环收敛时重试，不会出现「终态已落、事件永久缺失」）；
//   - 他方已处理：全档零行 ⇒ Outbox 不写第二行；
//   - 投递补做幂等：失败行保留、成功才标记、已投递不再出现；
//   - 接管撤回：回 created 与撤回未投递行同一事务。
//
// 反向验证：砸掉 bq_finalize_outbox 表 ⇒ 整个终态写回滚（这正是要买的行为——
// 状态与事件要么同生要么都不落）。

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func finalizeOutboxFixture(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.FinalizeOutbox{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func outboxEvent(sessionID, to string) model.FinalizeOutbox {
	return model.FinalizeOutbox{
		EventID:   "finalize:" + sessionID + ":" + to,
		SessionID: sessionID,
		CaseID:    "c1",
		Type:      "session_finished",
		Level:     "error",
		Payload:   []byte(`{"error":"boom"}`),
		CreatedAt: time.Now(),
	}
}

// TestFinalizeOutboxAtomicSameTx 原子性正向 + 反向：
// 正向：终态 CAS 命中 ⇒ Outbox 行随事务落库；
// 反向：砸掉 Outbox 表 ⇒ 整个终态写回滚（会话留 running）——状态与事件同生共死。
func TestFinalizeOutboxAtomicSameTx(t *testing.T) {
	ctx := context.Background()

	// 正向。
	db := finalizeOutboxFixture(t)
	if err := db.Create(&model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionRunning}).Error; err != nil {
		t.Fatal(err)
	}
	from, ok, err := FinalizeSessionStatus(ctx, db, "s1", model.SessionFailed, outboxEvent("s1", model.SessionFailed),
		model.SessionRunning, model.SessionWaitingApproval)
	if err != nil || !ok || from != model.SessionRunning {
		t.Fatalf("终态写应命中 running 起点: from=%q ok=%v err=%v", from, ok, err)
	}
	var rows []model.FinalizeOutbox
	if err := db.Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].EventID != "finalize:s1:failed" {
		t.Fatalf("Outbox 行应随同一事务落库，实际 %+v", rows)
	}

	// 反向：表没了 ⇒ 状态迁移回滚。
	db2 := finalizeOutboxFixture(t)
	if err := db2.Create(&model.Session{SessionID: "s2", CaseID: "c1", Status: model.SessionRunning}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db2.Migrator().DropTable(&model.FinalizeOutbox{}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := FinalizeSessionStatus(ctx, db2, "s2", model.SessionFailed, outboxEvent("s2", model.SessionFailed),
		model.SessionRunning, model.SessionWaitingApproval); err == nil {
		t.Fatal("Outbox 写失败必须让整个终态写失败（同事务），不得静默半落")
	}
	var st string
	if err := db2.Model(&model.Session{}).Where("session_id = ?", "s2").Pluck("status", &st).Error; err != nil {
		t.Fatal(err)
	}
	if st != model.SessionRunning {
		t.Fatalf("Outbox 写失败时状态迁移必须回滚（会话留 running 供恢复循环重试），实际 %q", st)
	}
}

// TestFinalizeOutboxZeroRowWritesNothing 他方已处理（全档零行）⇒ Outbox 不写第二行。
func TestFinalizeOutboxZeroRowWritesNothing(t *testing.T) {
	db := finalizeOutboxFixture(t)
	ctx := context.Background()
	// 会话已经是终态（他方收敛）：两条起点都零行。
	if err := db.Create(&model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionCancelled}).Error; err != nil {
		t.Fatal(err)
	}
	from, ok, err := FinalizeSessionStatus(ctx, db, "s1", model.SessionFailed, outboxEvent("s1", model.SessionFailed),
		model.SessionRunning, model.SessionWaitingApproval)
	if err != nil || ok || from != "" {
		t.Fatalf("全档零行应返回 from=\"\"/ok=false，实际 from=%q ok=%v err=%v", from, ok, err)
	}
	var n int64
	db.Model(&model.FinalizeOutbox{}).Count(&n)
	if n != 0 {
		t.Fatalf("他方已处理时不得写 Outbox 行，实际 %d", n)
	}
}

// TestFlushFinalizeOutboxIdempotent 投递补做：失败行保留（停止后续投递，保序）、
// 成功才标记、已投递不再出现、重复标记幂等。
func TestFlushFinalizeOutboxIdempotent(t *testing.T) {
	db := finalizeOutboxFixture(t)
	ctx := context.Background()
	// 两条待投递行。
	for _, id := range []string{"finalize:s1:failed", "finalize:s2:failed"} {
		ev := outboxEvent(id[len("finalize:"):len(id)-len(":failed")], model.SessionFailed)
		if err := db.Create(&ev).Error; err != nil {
			t.Fatal(err)
		}
	}

	calls := 0
	failFirst := true
	n, err := FlushFinalizeOutbox(ctx, db, FinalizeOutboxBatch, func(ev model.FinalizeOutbox) error {
		calls++
		if failFirst && ev.EventID == "finalize:s1:failed" {
			return context.DeadlineExceeded
		}
		return nil
	})
	if err == nil {
		t.Fatal("首行投递失败必须把错误带回来")
	}
	if n != 0 || calls != 1 {
		t.Fatalf("失败必须停在首行（保序），实际 delivered=%d calls=%d", n, calls)
	}
	var pending int64
	db.Model(&model.FinalizeOutbox{}).Where("delivered = ?", false).Count(&pending)
	if pending != 2 {
		t.Fatalf("失败行必须保留，实际未投递 %d 条", pending)
	}

	// 恢复后整批投递成功。
	failFirst = false
	calls = 0
	if n, err = FlushFinalizeOutbox(ctx, db, FinalizeOutboxBatch, func(ev model.FinalizeOutbox) error {
		calls++
		return nil
	}); err != nil || n != 2 || calls != 2 {
		t.Fatalf("恢复后应投递 2 条，实际 n=%d calls=%d err=%v", n, calls, err)
	}
	// 已投递不再出现；重复跑 = 0 条（幂等）。
	if n, err := FlushFinalizeOutbox(ctx, db, FinalizeOutboxBatch, func(ev model.FinalizeOutbox) error {
		t.Fatal("已投递行不得再投")
		return nil
	}); err != nil || n != 0 {
		t.Fatalf("重复补做应 0 条，实际 n=%d err=%v", n, err)
	}
}

// TestReopenSessionDroppingFinalize 接管续跑：回 created 与撤回未投递的 succeeded
// 事件同一事务；已投递的行不撤。
func TestReopenSessionDroppingFinalize(t *testing.T) {
	db := finalizeOutboxFixture(t)
	ctx := context.Background()
	if err := db.Create(&model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionSucceeded}).Error; err != nil {
		t.Fatal(err)
	}
	ev := outboxEvent("s1", model.SessionSucceeded)
	ev.Level = "info"
	if err := db.Create(&ev).Error; err != nil {
		t.Fatal(err)
	}

	// 未投递：撤回生效。
	reopened, err := ReopenSessionDroppingFinalize(ctx, db, "s1", ev.EventID)
	if err != nil || !reopened {
		t.Fatalf("接管撤回应成功: reopened=%v err=%v", reopened, err)
	}
	var st string
	db.Model(&model.Session{}).Where("session_id = ?", "s1").Pluck("status", &st)
	if st != model.SessionCreated {
		t.Fatalf("应回 created，实际 %q", st)
	}
	var n int64
	db.Model(&model.FinalizeOutbox{}).Count(&n)
	if n != 0 {
		t.Fatalf("未投递的 succeeded 事件应被撤回，实际残留 %d", n)
	}

	// 已投递：不撤（至少一次语义下不追回），但状态照常回 created。
	if err := db.Create(&model.Session{SessionID: "s2", CaseID: "c1", Status: model.SessionSucceeded}).Error; err != nil {
		t.Fatal(err)
	}
	ev2 := outboxEvent("s2", model.SessionSucceeded)
	ev2.Level = "info"
	if err := db.Create(&ev2).Error; err != nil {
		t.Fatal(err)
	}
	if err := MarkFinalizeEventDelivered(ctx, db, ev2.EventID); err != nil {
		t.Fatal(err)
	}
	reopened, err = ReopenSessionDroppingFinalize(ctx, db, "s2", ev2.EventID)
	if err != nil || !reopened {
		t.Fatalf("已投递行的接管续跑应成功: reopened=%v err=%v", reopened, err)
	}
	db.Model(&model.FinalizeOutbox{}).Count(&n)
	if n != 1 {
		t.Fatalf("已投递行不得撤回，实际 %d", n)
	}
}
