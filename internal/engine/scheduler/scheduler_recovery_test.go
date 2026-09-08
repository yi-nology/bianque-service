package scheduler_test

// 审批中断恢复测试（实弹缺口 2026-09-08）：approved 未核销 + 会话卡 waiting_approval → 恢复重入收敛。

import (
	"context"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func recoveryFixture(t *testing.T, f fixture, tokenUsed bool) *model.Approval {
	t.Helper()
	now := time.Now()
	_ = now
	sess := &model.Session{SessionID: "sess-rec-" + randHex(4), CaseID: "0908-rec1",
		Entry: "incident", Host: "localhost", Status: "waiting_approval"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	planStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		AgentSlug: "workflow/heal-plan", StepType: "plan", Depth: 1, Status: "succeeded"}
	if err := f.db.Create(planStep).Error; err != nil {
		t.Fatal(err)
	}
	apStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		ParentStepID: &planStep.ID, AgentSlug: "compliance/change-control",
		StepType: "approval", Depth: 1, Status: "waiting_approval"}
	if err := f.db.Create(apStep).Error; err != nil {
		t.Fatal(err)
	}
	plan := protocol.Report{
		AgentName: "自愈方案Agent", Domain: "自愈方案", Symptom: "检测对象：localhost。恢复测试。",
		Recommendation: &protocol.Rec{Action: protocol.ActionTune, Steps: protocol.StringList{"echo RECOVER-OK"},
			RequiresApproval: true, RequiresExecution: true},
		RequestType: "tune", Rollback: "无需回退", Confidence: protocol.ConfidenceHigh,
		Summary: "恢复测试方案", Decision: protocol.DecisionPending, Scope: "in",
	}
	// 走真实 Submit→Decide 产生搁浅单：decide_token_hash 由决策路径写入（与生产一致）。
	aid, err := f.gate.Submit(context.Background(), sess, apStep, &plan, 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := f.gate.Decide(context.Background(), aid, "approved", "tester", "", ""); err != nil || !ok {
		t.Fatalf("批准失败: ok=%v err=%v", ok, err)
	}
	if tokenUsed {
		if err := f.db.Model(&model.Approval{}).Where("approval_id = ?", aid).
			Update("token_used_at", now).Error; err != nil {
			t.Fatal(err)
		}
	}
	// 回填决策时间到宽限期（30s）之外：模拟"中断已有一段时间"的搁浅单。
	if err := f.db.Model(&model.Approval{}).Where("approval_id = ?", aid).
		Update("decided_at", now.Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	a, err := f.gate.Get(context.Background(), aid)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// 恢复主线：approved 未核销 → 重入执行尾段 → 会话 succeeded + 执行/验证环节齐 + 补 decided 事件。
func TestRecoverApprovedResumesExecution(t *testing.T) {
	f := newFixture(t, time.Minute)
	a := recoveryFixture(t, f, false)

	if err := f.sched.RecoverApproved(context.Background()); err != nil {
		t.Fatal(err)
	}

	var sess model.Session
	if err := f.db.Where("session_id = ?", a.SessionID).First(&sess).Error; err != nil {
		t.Fatal(err)
	}
	if sess.Status != "succeeded" {
		t.Fatalf("恢复后会话应 succeeded: %s（final=%q）", sess.Status, sess.FinalReport)
	}
	steps, err := repo.ListStepsBySession(context.Background(), f.db, a.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	kind := map[string]string{}
	for _, s := range steps {
		kind[s.AgentSlug] = s.Status
	}
	if kind["workflow/heal-execute"] != "succeeded" || kind["compliance/post-verify"] != "succeeded" {
		t.Fatalf("执行/验证环节应成功: %v", kind)
	}
	var evCount int64
	f.db.Model(&model.Event{}).Where("session_id = ? AND type = ?", a.SessionID, "approval_decided").Count(&evCount)
	if evCount == 0 {
		t.Fatal("恢复应补发 approval_decided 事件（审计连续）")
	}
}

// 恢复边界：token 已核销（执行中被打断）不自动重跑——会话保持 waiting_approval 留人工。
func TestRecoverApprovedSkipsConsumed(t *testing.T) {
	f := newFixture(t, time.Minute)
	a := recoveryFixture(t, f, true)

	if err := f.sched.RecoverApproved(context.Background()); err != nil {
		t.Fatal(err)
	}
	var sess model.Session
	if err := f.db.Where("session_id = ?", a.SessionID).First(&sess).Error; err != nil {
		t.Fatal(err)
	}
	if sess.Status != "waiting_approval" {
		t.Fatalf("token 已核销的会话不应自动重跑: %s", sess.Status)
	}
}

// 恢复边界：审批 expired 后编排进程死亡 → 会话按 deny by default 收敛 failed（不再永久搁浅）。
func TestRecoverApprovedExpiredConverges(t *testing.T) {
	f := newFixture(t, time.Minute)
	now := time.Now()
	sess := &model.Session{SessionID: "sess-rec-exp-" + randHex(4), CaseID: "0908-rec2",
		Entry: "incident", Host: "localhost", Status: "waiting_approval"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	planStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		AgentSlug: "workflow/heal-plan", StepType: "plan", Depth: 1, Status: "succeeded"}
	if err := f.db.Create(planStep).Error; err != nil {
		t.Fatal(err)
	}
	apStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		ParentStepID: &planStep.ID, AgentSlug: "compliance/change-control",
		StepType: "approval", Depth: 1, Status: "waiting_approval"}
	if err := f.db.Create(apStep).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Create(&model.Approval{ApprovalID: "appr-rec-exp-" + randHex(4),
		CaseID: sess.CaseID, SessionID: sess.SessionID, StepID: apStep.ID,
		PlanReport: []byte(`{}`), PlanHash: "x", RequestType: "tune", RiskLevel: 2,
		Status: "expired", ExpiresAt: now.Add(-time.Minute), CreatedAt: now.Add(-31 * time.Minute)}).Error; err != nil {
		t.Fatal(err)
	}

	if err := f.sched.RecoverApproved(context.Background()); err != nil {
		t.Fatal(err)
	}
	var after model.Session
	if err := f.db.Where("session_id = ?", sess.SessionID).First(&after).Error; err != nil {
		t.Fatal(err)
	}
	if after.Status != "failed" {
		t.Fatalf("过期搁浅会话应 deny by default 收敛 failed: %s", after.Status)
	}
}
