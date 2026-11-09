package hostdiag

// 诊断包「等待审批态」两数（批次五百四十四）。
//
// 为什么要这两个数：waiting_approval 是审批/提问挂起的唯一停留点，挂起期的会话状态
// 迁移写一旦丢失，会话就永久滞留在该态（终态写只认 running 起点 ⇒ 会话永不入终态）。
// 但「在等人决策」与「等不到人了」是**两种状态**，混成一个数就看不出故障：
//   - waiting_approval：此刻在等人决策的会话数（正常态）；
//   - stalled_waiting：其中审批单已终态、决策已过宽限期的（故障态——按定义是滞留）。
//
// 口径钉在用例里：审批单仍是 pending 的不算滞留；决策刚落地（宽限期内）不算滞留；
// 会话不在等待审批态的不算。

import (
	"context"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

func TestSessionsSectionWaitingAndStalled(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Approval{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	seed := []struct {
		id, status string
	}{
		{"s-wait-stalled", model.SessionWaitingApproval}, // 滞留（下方配已批准且久远的审批单）
		{"s-wait-pending", model.SessionWaitingApproval}, // 正常等待（审批单仍 pending）
		{"s-wait-fresh", model.SessionWaitingApproval},   // 刚决策（宽限期内，不算滞留）
		{"s-running", model.SessionRunning},              // 不在等待态
	}
	for _, s := range seed {
		if err := db.Create(&model.Session{SessionID: s.id, CaseID: "c-" + s.id, Status: s.status}).Error; err != nil {
			t.Fatal(err)
		}
	}
	decided := time.Now().Add(-30 * time.Minute)
	fresh := time.Now()
	approvals := []model.Approval{
		{ApprovalID: "a-stalled", CaseID: "c-s-wait-stalled", SessionID: "s-wait-stalled",
			PlanReport: []byte("{}"), PlanHash: "h1", RequestType: "kill", RiskLevel: 1,
			Status: model.ApprovalApproved, DecidedAt: &decided, ExpiresAt: time.Now().Add(time.Hour)},
		{ApprovalID: "a-pending", CaseID: "c-s-wait-pending", SessionID: "s-wait-pending",
			PlanReport: []byte("{}"), PlanHash: "h2", RequestType: "kill", RiskLevel: 1,
			Status: model.ApprovalPending, ExpiresAt: time.Now().Add(time.Hour)},
		{ApprovalID: "a-fresh", CaseID: "c-s-wait-fresh", SessionID: "s-wait-fresh",
			PlanReport: []byte("{}"), PlanHash: "h3", RequestType: "kill", RiskLevel: 1,
			Status: model.ApprovalRejected, DecidedAt: &fresh, ExpiresAt: time.Now().Add(time.Hour)},
	}
	for i := range approvals {
		if err := db.Create(&approvals[i]).Error; err != nil {
			t.Fatal(err)
		}
	}

	b, err := NewDiagSvc(db, "v").Bundle(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	stats, ok := b["sessions"].(map[string]any)
	if !ok {
		t.Fatalf("sessions 段类型不符: %#v", b["sessions"])
	}
	if e, has := stats["stalled_waiting_error"]; has {
		t.Fatalf("滞留计数查询失败（诊断面不可谎报零）: %v", e)
	}
	if got, _ := stats["waiting_approval"].(int64); got != 3 {
		t.Fatalf("等待审批态会话数应为 3，实际 %d", got)
	}
	if got, _ := stats["stalled_waiting"].(int64); got != 1 {
		t.Fatalf("滞留等待审批态会话数应为 1（只有已批准且久远的那个），实际 %d", got)
	}
}
