package repo

// 批次五百四十四：等待审批态的会话状态迁移不许丢失。
//
// 缺口本体：挂起期（waiting_approval）的会话状态迁移写此前**丢弃返回值**——
// 「写不进去」（DB 故障）与「他方已处理」（零行竞态）都无声。回迁写一旦丢失，
// 会话永久滞留在 waiting_approval ⇒ 终态写只认 running 起点 ⇒ 零行 ⇒ 会话永不入
// 终态（终报已落、状态不落、事件谎报），且恢复循环对它无能为力
// （RecoverInterrupted 只扫 running；RecoverApproved 对「已批准且 token 已核销」的
// 审批单按设计跳过——不自动重跑，可能已有副作用）。
//
// 本文件钉的是**收敛写的三种结局必须可分辨**：命中（from=起点）、他方已处理
// （零行无错）、写失败（err 非空）。混在一起就等于「什么都没说」。

import (
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// seedSessionStatus 落一条指定状态的会话行。
func seedSessionStatus(t *testing.T, db *gorm.DB, sessionID, status string) {
	t.Helper()
	sess := &model.Session{SessionID: sessionID, CaseID: "case-" + sessionID, Status: status}
	if err := db.Create(sess).Error; err != nil {
		t.Fatalf("落会话失败: %v", err)
	}
}

// sessionStatus 读回会话状态。
func sessionStatus(t *testing.T, db *gorm.DB, sessionID string) string {
	t.Helper()
	var st string
	if err := db.Model(&model.Session{}).Where("session_id = ?", sessionID).
		Pluck("status", &st).Error; err != nil {
		t.Fatal(err)
	}
	return st
}

// injectSessionStatusFault 只让 bq_session 的状态 UPDATE 失败（模拟库只写不进去）。
// 按 Dest 形态判（状态迁移走 Update("status", to)，Dest 是字符串值）而不是按表名，
// 免得把别处的 UPDATE 一并打挂。
func injectSessionStatusFault(t *testing.T, db *gorm.DB, name string) {
	t.Helper()
	if err := db.Callback().Update().Before("gorm:update").Register(name, func(d *gorm.DB) {
		if d.Statement == nil || d.Statement.Table != "bq_session" {
			return
		}
		switch dest := d.Statement.Dest.(type) {
		case map[string]any:
			if _, ok := dest["status"]; !ok {
				return
			}
		case string:
		default:
			return
		}
		d.AddError(errors.New("注入的写故障: database is locked"))
	}); err != nil {
		t.Fatal(err)
	}
}

// 判据 1：正常路径命中 running 起点（不是修复路径）。
func TestConvergeSessionStatusHitsRunningStart(t *testing.T) {
	db, ctx := repoFixture(t)
	seedSessionStatus(t, db, "s1", model.SessionRunning)

	from, ok, err := ConvergeSessionStatus(ctx, db, "s1", model.SessionSucceeded,
		model.SessionRunning, model.SessionWaitingApproval)
	if err != nil || !ok {
		t.Fatalf("running→succeeded 应命中: ok=%v err=%v", ok, err)
	}
	if from != model.SessionRunning {
		t.Fatalf("命中起点应为 running（正常路径），实际 %q", from)
	}
	if got := sessionStatus(t, db, "s1"); got != model.SessionSucceeded {
		t.Fatalf("库内终态应为 succeeded，实际 %q", got)
	}
}

// 判据 2（**本批核心**）：会话滞留在 waiting_approval 时，终态写仍要落得住。
//
// 这一条就是 215 之后那类「会话永不入终态」的修复点：挂起期回迁写丢失 ⇒ 会话卡在
// waiting_approval ⇒ 旧实现只认 running 起点的终态写零行 ⇒ 会话永久滞留。
func TestConvergeSessionStatusRepairsStalledWaiting(t *testing.T) {
	db, ctx := repoFixture(t)
	seedSessionStatus(t, db, "s1", model.SessionWaitingApproval)

	from, ok, err := ConvergeSessionStatus(ctx, db, "s1", model.SessionSucceeded,
		model.SessionRunning, model.SessionWaitingApproval)
	if err != nil || !ok {
		t.Fatalf("滞留等待审批态也应能收敛到终态: ok=%v err=%v", ok, err)
	}
	if from != model.SessionWaitingApproval {
		t.Fatalf("命中起点应为 waiting_approval（修复路径），实际 %q", from)
	}
	if got := sessionStatus(t, db, "s1"); got != model.SessionSucceeded {
		t.Fatalf("库内终态应为 succeeded，实际 %q", got)
	}
}

// 判据 3：全档零行 = 他方已处理（不是故障）——必须与「写失败」可分辨。
func TestConvergeSessionStatusZeroRowsMeansHandledElsewhere(t *testing.T) {
	db, ctx := repoFixture(t)
	seedSessionStatus(t, db, "s1", model.SessionCancelled)

	from, ok, err := ConvergeSessionStatus(ctx, db, "s1", model.SessionSucceeded,
		model.SessionRunning, model.SessionWaitingApproval)
	if err != nil {
		t.Fatalf("他方已处理不应报错: %v", err)
	}
	if ok {
		t.Fatal("已终态的会话不该被收敛写命中")
	}
	if from != "" {
		t.Fatalf("零行时不应有命中起点，实际 %q", from)
	}
	if got := sessionStatus(t, db, "s1"); got != model.SessionCancelled {
		t.Fatalf("零行收敛不得改状态，实际 %q", got)
	}
}

// 判据 4：写失败必须报错（不吞）——吞掉就与「他方已处理」不可分辨，缺口不可见。
func TestConvergeSessionStatusSurfacesWriteFailure(t *testing.T) {
	db, ctx := repoFixture(t)
	seedSessionStatus(t, db, "s1", model.SessionRunning)
	injectSessionStatusFault(t, db, "fault-session-status")

	from, ok, err := ConvergeSessionStatus(ctx, db, "s1", model.SessionSucceeded,
		model.SessionRunning, model.SessionWaitingApproval)
	if err == nil {
		t.Fatal("写失败必须报错，不得静默")
	}
	if ok {
		t.Fatal("写失败不得返回命中")
	}
	if from != model.SessionRunning {
		t.Fatalf("err 时应返回尝试失败的那一档起点（供指标打标签），实际 %q", from)
	}
	if got := sessionStatus(t, db, "s1"); got != model.SessionRunning {
		t.Fatalf("写失败不得改状态，实际 %q", got)
	}
}

// 判据 5：非法起点被状态机白名单拒绝（收敛写不得绕过 model.SessionTransitions）。
func TestConvergeSessionStatusRejectsIllegalStart(t *testing.T) {
	db, ctx := repoFixture(t)
	seedSessionStatus(t, db, "s1", model.SessionCreated)

	from, ok, err := ConvergeSessionStatus(ctx, db, "s1", model.SessionSucceeded, model.SessionCreated)
	if err == nil {
		t.Fatal("created→succeeded 是非法迁移，应报错")
	}
	if ok {
		t.Fatal("非法迁移不得返回命中")
	}
	if from != model.SessionCreated {
		t.Fatalf("err 时应返回尝试失败的那一档起点，实际 %q", from)
	}
	if got := sessionStatus(t, db, "s1"); got != model.SessionCreated {
		t.Fatalf("非法迁移不得落库，实际 %q", got)
	}
}

// 判据 6：滞留计数口径——审批单已终态且决策过宽限期的才算滞留。
func TestCountStalledWaitingSessions(t *testing.T) {
	db, ctx := repoFixture(t)
	// 滞留：会话在等待审批态，审批单已批准且决策已久。
	seedSessionStatus(t, db, "s1", model.SessionWaitingApproval)
	decided := time.Now().Add(-10 * time.Minute)
	seedApprovalRow(t, db, "s1", "a1", model.ApprovalApproved, &decided, time.Now().Add(time.Hour))
	// 不滞留：审批单仍是 pending（活流程在等决策）。
	seedSessionStatus(t, db, "s2", model.SessionWaitingApproval)
	seedApprovalRow(t, db, "s2", "a2", model.ApprovalPending, nil, time.Now().Add(time.Hour))
	// 不滞留：会话不在等待审批态。
	seedSessionStatus(t, db, "s3", model.SessionRunning)
	decided3 := time.Now().Add(-10 * time.Minute)
	seedApprovalRow(t, db, "s3", "a3", model.ApprovalApproved, &decided3, time.Now().Add(time.Hour))
	// 不滞留：决策刚落地（宽限期内，正常回迁窗口）。
	seedSessionStatus(t, db, "s4", model.SessionWaitingApproval)
	just := time.Now()
	seedApprovalRow(t, db, "s4", "a4", model.ApprovalRejected, &just, time.Now().Add(time.Hour))

	n, err := CountStalledWaitingSessions(ctx, db, time.Minute)
	if err != nil {
		t.Fatalf("滞留计数失败: %v", err)
	}
	if n != 1 {
		t.Fatalf("滞留计数应为 1（只有 s1 滞留），实际 %d", n)
	}
}

// seedApprovalRow 落一条审批单（not-null 列齐备）。
func seedApprovalRow(t *testing.T, db *gorm.DB, sessionID, approvalID, status string,
	decidedAt *time.Time, expiresAt time.Time) {
	t.Helper()
	row := &model.Approval{
		ApprovalID: approvalID, CaseID: "case-" + sessionID, SessionID: sessionID,
		PlanReport: []byte("{}"), PlanHash: "hash-" + approvalID,
		RequestType: "kill", RiskLevel: 1, Status: status,
		DecidedAt: decidedAt, ExpiresAt: expiresAt,
	}
	if err := db.Create(row).Error; err != nil {
		t.Fatalf("落审批单失败: %v", err)
	}
}
