package repo

// Store 域组合根：域指针共享同一连接，方法委托与包级函数等价。

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestStoreDomainComposition(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}, &model.ChainNodeResult{}, &model.Event{}, &model.Approval{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	if err := db.Create(&model.Session{SessionID: "s1", CaseID: "c1", Entry: "chain", Host: "h1", Status: model.SessionCreated, Creator: "u1"}).Error; err != nil {
		t.Fatalf("建会话失败: %v", err)
	}
	st := NewStore(db)
	ctx := context.Background()

	if _, err := st.Sessions.Get(ctx, "s1"); err != nil {
		t.Fatalf("Sessions.Get: %v", err)
	}
	if err := st.Inputs.Admit(ctx, &model.SessionInput{SessionID: "s1", Content: "hi"}); err != nil {
		t.Fatalf("Inputs.Admit: %v", err)
	}
	rows, err := st.Inputs.ListAdmitted(ctx, "s1")
	if err != nil || len(rows) != 1 {
		t.Fatalf("Inputs.ListAdmitted: %+v err=%v", rows, err)
	}
	if err := st.Nodes.Save(ctx, &model.ChainNodeResult{SessionID: "s1", NodeID: "n1", Ref: "expert:a", Status: "succeeded", Report: `{}`}); err != nil {
		t.Fatalf("Nodes.Save: %v", err)
	}
	if row, err := st.Nodes.Get(ctx, "s1", "n1"); err != nil || row == nil || row.NodeID != "n1" {
		t.Fatalf("Nodes.Get: %+v err=%v", row, err)
	}
	if list, err := st.Nodes.List(ctx, "s1"); err != nil || len(list) != 1 {
		t.Fatalf("Nodes.List: %+v err=%v", list, err)
	}
	// 事件域与产物域共享同一连接：写入后 MaxID/Between 可见。
	if err := db.Create(&model.Event{SessionID: "s1", Type: "t", Level: "info", Payload: MustPayload(nil)}).Error; err != nil {
		t.Fatalf("seed event: %v", err)
	}
	max, err := st.Events.MaxID(ctx, "s1")
	if err != nil || max == 0 {
		t.Fatalf("Events.MaxID: %d err=%v", max, err)
	}
	evs, err := st.Events.Between(ctx, "s1", 1, max, 0, 100)
	if err != nil || len(evs) == 0 {
		t.Fatalf("Events.Between: %+v err=%v", evs, err)
	}
	// 审批域：创建→读回→决策 CAS 全经域 Repo，共享同一连接。
	if err := st.Approvals.Create(ctx, &model.Approval{
		ApprovalID: "a1", CaseID: "c1", SessionID: "s1", Status: model.ApprovalPending,
		RequestType: "step", CreatedBy: "u1", CreatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("Approvals.Create: %v", err)
	}
	if a, err := st.Approvals.Get(ctx, "a1"); err != nil || a == nil || a.Status != model.ApprovalPending {
		t.Fatalf("Approvals.Get: %+v err=%v", a, err)
	}
	if ok, err := st.Approvals.Decide(ctx, "a1", model.ApprovalApproved, "u2", "ok", ""); err != nil || !ok {
		t.Fatalf("Approvals.Decide: ok=%v err=%v", ok, err)
	}
	if a, err := st.Approvals.Get(ctx, "a1"); err != nil || a.Status != model.ApprovalApproved {
		t.Fatalf("Approvals.Get after decide: %+v err=%v", a, err)
	}
	if n, err := st.Approvals.Count(ctx, model.ApprovalApproved, ""); err != nil || n != 1 {
		t.Fatalf("Approvals.Count: n=%d err=%v", n, err)
	}
	if rows, err := st.Approvals.List(ctx, model.ApprovalApproved, "", 10, 0); err != nil || len(rows) != 1 {
		t.Fatalf("Approvals.List: %+v err=%v", rows, err)
	}
	// 知识域：同一连接上的检索事件取数面可用（空结果也算通）。
	if _, err := st.Knowledge.ListToolEventsSince(ctx, time.Now().Add(-time.Hour), 10, ""); err != nil {
		t.Fatalf("Knowledge.ListToolEventsSince: %v", err)
	}
}
