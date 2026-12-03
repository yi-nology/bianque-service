package approval

// DecideSystem 策略代批单测（spec 2026-09-14-policy-modes-audit-gate-design §5 插点一）：
// auto/full 模式矩阵放行 → 审批单由策略决策（decided_by=system_policy），token/事件与
// 人工决策同一语义；L4 恒拒绝；过期单 deny by default；一次性决策（二竞态落 409 语义 false）。

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/yi-nology/goagent-kernel/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/yi-nology/goagent-kernel/protocol"
)

func dsFixture(t *testing.T, risk int, requestType string) (*ApprovalSvc, *gorm.DB, string) {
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
	sess := &model.Session{SessionID: "sess-ds-test", CaseID: "0914-dst1", Entry: "incident",
		Host: "localhost", Status: "waiting_approval"}
	db.Create(sess)
	step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		AgentSlug: "compliance/change-control", StepType: "approval", Depth: 1, Status: "waiting_approval"}
	db.Create(step)
	repo.EnableCreatorScope(db) // 批733：手挂过滤已收编谓词，夹具挂真实回调
	svc := NewApprovalSvc(db, eventbus.New(), time.Minute, "test-secret")
	plan := &protocol.Report{
		AgentName: "自愈方案Agent", Domain: "自愈方案",
		Symptom: "检测对象：localhost。负载高。", Conclusion: "需重启服务",
		Recommendation: &protocol.Rec{
			Action: protocol.ActionNone, Steps: protocol.StringList{"systemctl restart app"},
			RequiresApproval: true,
		},
		RequestType: requestType, Risk: "低风险", Rollback: "回滚脚本",
		Confidence: protocol.ConfidenceHigh, Summary: "重启方案", Decision: protocol.DecisionPending, Scope: "in",
	}
	aid, err := svc.Submit(context.Background(), sess, step, plan, risk, []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	return svc, db, aid
}

func TestDecideSystemApproves(t *testing.T) {
	svc, db, aid := dsFixture(t, 2, "restart")
	ok, err := svc.DecideSystem(context.Background(), aid, "approved", "auto 模式：风险 L2 ≤ 代批上限")
	if err != nil || !ok {
		t.Fatalf("代批应成功: ok=%v err=%v", ok, err)
	}
	a, err := svc.Get(context.Background(), aid)
	if err != nil {
		t.Fatal(err)
	}
	if a.Status != "approved" || a.DecidedBy != "system_policy" {
		t.Fatalf("status=%s decided_by=%q， want approved/system_policy", a.Status, a.DecidedBy)
	}
	if a.DecisionNote == "" || !strings.Contains(a.DecisionNote, "策略代批") {
		t.Fatalf("决策备注应记录代批依据，got %q", a.DecisionNote)
	}
	// token 语义与人工批准一致：AwaitDecision 取推导 token（公开面；不触私有签名），可一次性核销。
	_, token, _, aerr := svc.AwaitDecision(context.Background(), aid)
	if aerr != nil || token == "" {
		t.Fatalf("已批准单应可取推导 token: token=%q err=%v", token, aerr)
	}
	if ok, err := svc.ConsumeToken(context.Background(), aid, token); err != nil || !ok {
		t.Fatalf("代批签发的 token 应可核销: ok=%v err=%v", ok, err)
	}
	if ok, _ := svc.ConsumeToken(context.Background(), aid, token); ok {
		t.Fatal("token 应一次性（二次核销拒绝）")
	}
	// 重复决策：行已非 pending，返回 false（409 语义）。
	if ok, _ := svc.DecideSystem(context.Background(), aid, "approved", "again"); ok {
		t.Fatal("已决策单二次代批应返回 false")
	}
	_ = db
}

func TestDecideSystemRefusesL4(t *testing.T) {
	svc, _, aid := dsFixture(t, 4, "delete")
	if _, err := svc.DecideSystem(context.Background(), aid, "approved", "x"); err == nil {
		t.Fatal("L4 不允许策略代批")
	}
	a, _ := svc.Get(context.Background(), aid)
	if a.Status != "pending" {
		t.Fatalf("拒绝后代批单应保持 pending，got %s", a.Status)
	}
}

func TestDecideSystemRefusesExpired(t *testing.T) {
	svc, db, aid := dsFixture(t, 2, "restart")
	// 直接把审批行改到已过期（deny by default 红线：过期单不得批准）。
	if err := db.Model(&model.Approval{}).Where("approval_id = ?", aid).
		Update("expires_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DecideSystem(context.Background(), aid, "approved", "x"); err == nil {
		t.Fatal("过期单不允许代批")
	}
	a, _ := svc.Get(context.Background(), aid)
	if a.Status != "expired" {
		t.Fatalf("过期单应被收敛 expired，got %s", a.Status)
	}
}
