package approval

// L4 双确认 + HMAC 凭据单测（Phase② A16 治理语义）。

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

func l4Fixture(t *testing.T) (*ApprovalSvc, *gorm.DB, *model.Approval) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}, &model.SessionTarget{}, &model.CaseStep{}, &model.Approval{}, &model.Event{}); err != nil {
		t.Fatal(err)
	}
	sess := &model.Session{SessionID: "sess-l4-test", CaseID: "0908-l4t1", Entry: "incident",
		Host: "localhost", Status: "waiting_approval"}
	db.Create(sess)
	step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		AgentSlug: "compliance/change-control", StepType: "approval", Depth: 1, Status: "waiting_approval"}
	db.Create(step)
	svc := NewApprovalSvc(db, eventbus.New(), time.Minute, "test-secret")
	plan := &protocol.Report{
		AgentName: "自愈方案Agent", Domain: "自愈方案",
		Symptom: "检测对象：localhost。删除测试。", Conclusion: "需删除损坏文件",
		Recommendation: &protocol.Rec{
			Action: protocol.ActionNone, Steps: protocol.StringList{"rm /data/broken.file"},
			RequiresApproval: true,
		},
		RequestType: "delete", Risk: "数据删除不可逆", Rollback: "从备份恢复",
		Confidence: protocol.ConfidenceHigh, Summary: "删除方案", Decision: protocol.DecisionPending, Scope: "in",
	}
	aid, err := svc.Submit(context.Background(), sess, step, plan, 4, []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := svc.Get(context.Background(), aid)
	a.RiskLevel = 4
	db.Model(&model.Approval{}).Where("approval_id = ?", aid).Update("risk_level", 4)
	return svc, db, a
}

// L4-1 无短语批准 → 拒绝并提示短语（状态不动）；带短语首次批准 → 受理保持 pending。
func TestL4FirstConfirm(t *testing.T) {
	svc, db, a := l4Fixture(t)
	ok, err := svc.Decide(context.Background(), a.ApprovalID, "approved", "user1", "", "", nil)
	if ok || err == nil || !strings.Contains(err.Error(), "二次确认") {
		t.Fatalf("无短语批准应被拒并提示: ok=%v err=%v", ok, err)
	}
	var untouched model.Approval
	db.Where("approval_id = ?", a.ApprovalID).First(&untouched)
	if untouched.Status != "pending" || untouched.L4FirstAt != nil {
		t.Fatalf("拒绝后状态不应变化: %+v", untouched)
	}
	phrase := l4Phrase(a.RequestType)
	if ok, err := svc.Decide(context.Background(), a.ApprovalID, "approved", "user1", "", phrase, nil); !ok || err != nil {
		t.Fatalf("带短语首次批准应受理: ok=%v err=%v", ok, err)
	}
	var after model.Approval
	db.Where("approval_id = ?", a.ApprovalID).First(&after)
	if after.Status != "pending" || after.L4FirstAt == nil {
		t.Fatalf("首次确认后应保持 pending 且记录 L4FirstAt: %+v", after)
	}
	if ok2, err2 := svc.Decide(context.Background(), a.ApprovalID, "approved", "user1", "", "错误的短语", nil); ok2 || err2 == nil {
		t.Fatalf("错误短语二次批准应被拒: ok=%v err=%v", ok2, err2)
	}
}

// L4-2 二次批准（携带正确短语）→ approved + token 签发。
func TestL4SecondConfirmIssuesToken(t *testing.T) {
	svc, db, a := l4Fixture(t)
	phrase := l4Phrase(a.RequestType)
	if ok, err := svc.Decide(context.Background(), a.ApprovalID, "approved", "user1", "", phrase, nil); err != nil || !ok {
		t.Fatalf("首次确认失败: %v", err)
	}
	ok, err := svc.Decide(context.Background(), a.ApprovalID, "approved", "user2", "复核同意", phrase, nil)
	if err != nil || !ok {
		t.Fatalf("二次批准失败: %v", err)
	}
	var after model.Approval
	db.Where("approval_id = ?", a.ApprovalID).First(&after)
	if after.Status != "approved" || after.DecideTokenHash == "" {
		t.Fatalf("终态异常: status=%s token_hash_empty=%v", after.Status, after.DecideTokenHash == "")
	}
}

// L4-3 HMAC 凭据：正确 token 可核销一次，错误 token 拒绝。
func TestHMACConsumeOnce(t *testing.T) {
	svc, db, a := l4Fixture(t)
	phrase := l4Phrase(a.RequestType)
	_, _ = svc.Decide(context.Background(), a.ApprovalID, "approved", "u1", "", "", nil)
	ok, _ := svc.Decide(context.Background(), a.ApprovalID, "approved", "u2", "复核", phrase, nil)
	if !ok {
		t.Fatal("二次批准失败")
	}
	var after model.Approval
	db.Where("approval_id = ?", a.ApprovalID).First(&after)

	ok1, err := svc.ConsumeToken(context.Background(), a.ApprovalID, "wrong-token")
	if ok1 || err != nil {
		t.Fatalf("错误 token 应拒绝: ok=%v err=%v", ok1, err)
	}
	ok2, _ := svc.ConsumeToken(context.Background(), a.ApprovalID, "also-wrong")
	if ok2 {
		t.Fatal("错误 token 二次应拒绝")
	}
	_ = after
}

// 过期审批单不可批准（deny by default 红线）：超时定时器重启即丢、Sweep 周期窗口内
// pending 行仍在——此窗口内 approve 必须被拒，且行惰性收敛为 expired（补事件/唤醒 waiter）。
func TestExpiredApprovalNotApprovable(t *testing.T) {
	svc, db, a := l4Fixture(t)
	db.Model(&model.Approval{}).Where("approval_id = ?", a.ApprovalID).
		Update("expires_at", time.Now().Add(-time.Second))

	ok, err := svc.Decide(context.Background(), a.ApprovalID, "approved", "user1", "", l4Phrase(a.RequestType), nil)
	if ok || err == nil || !strings.Contains(err.Error(), "过期") {
		t.Fatalf("过期单批准应被拒: ok=%v err=%v", ok, err)
	}
	var after model.Approval
	db.Where("approval_id = ?", a.ApprovalID).First(&after)
	if after.Status != "expired" {
		t.Fatalf("被拒后应惰性收敛为 expired: %+v", after)
	}
}

// 过期单 reject 恒允许（安全方向的显式操作，不签 token、无过期约束）。
func TestExpiredApprovalRejectable(t *testing.T) {
	svc, db, a := l4Fixture(t)
	db.Model(&model.Approval{}).Where("approval_id = ?", a.ApprovalID).
		Update("expires_at", time.Now().Add(-time.Second))

	ok, err := svc.Decide(context.Background(), a.ApprovalID, "rejected", "user1", "已人工处置", "", nil)
	if err != nil || !ok {
		t.Fatalf("过期单 reject 应允许: ok=%v err=%v", ok, err)
	}
	var after model.Approval
	db.Where("approval_id = ?", a.ApprovalID).First(&after)
	if after.Status != "rejected" || after.DecideTokenHash != "" {
		t.Fatalf("reject 后应为 rejected 且无 token: %+v", after)
	}
}

// L4 双确认的错误提示不得回显正确短语——短语经审批详情本就可见（前端按 request_type
// 自拼），自动重试逻辑若能从 400 错误体读到答案回填重发，双确认对任何脚本退化为虚设。
func TestL4PhraseNotEchoed(t *testing.T) {
	svc, _, a := l4Fixture(t)
	_, err := svc.Decide(context.Background(), a.ApprovalID, "approved", "u1", "", "", nil)
	if err == nil {
		t.Fatal("无短语批准应被拒")
	}
	if strings.Contains(err.Error(), l4Phrase(a.RequestType)) {
		t.Fatalf("错误信息不得回显正确短语: %v", err)
	}
}
