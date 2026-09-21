package service

// 双副本审批语义（设计已就位、此前缺单测）：两副本共享 DB + HMAC secret，
// A 决策 → B 可无状态推导并核销执行凭据；secret 不一致则跨副本拒绝。
// 真双进程实弹记录仍待目标环境，本测试锁住语义契约。

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func dualReplicaFixture(t *testing.T, secret string) (a, b *ApprovalSvc, db *gorm.DB, aid string) {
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
	sess := &model.Session{SessionID: "sess-dual", CaseID: "dual-01", Entry: "incident",
		Host: "localhost", Status: "waiting_approval"}
	db.Create(sess)
	step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		AgentSlug: "compliance/change-control", StepType: "approval", Depth: 1, Status: "waiting_approval"}
	db.Create(step)
	// 同 secret = 同集群；不同时 B 无法验签（deny by default）
	a = NewApprovalSvc(db, eventbus.New(), time.Minute, secret)
	b = NewApprovalSvc(db, eventbus.New(), time.Minute, secret)
	plan := &protocol.Report{
		AgentName: "自愈方案Agent", Domain: "自愈方案",
		Symptom: "检测对象：localhost。双副本。", Conclusion: "echo dual",
		Recommendation: &protocol.Rec{
			Action: protocol.ActionTune, Steps: protocol.StringList{"echo DUAL-OK"},
			RequiresApproval: true, RequiresExecution: true,
		},
		RequestType: "tune", Rollback: "无需回退",
		Confidence: protocol.ConfidenceHigh, Summary: "双副本测试", Decision: protocol.DecisionPending, Scope: "in",
	}
	aid, err = a.Submit(context.Background(), sess, step, plan, 2, []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	return a, b, db, aid
}

// A 决策批准 → B 推导 token 并核销一次成功；二次核销拒绝。
func TestDualReplicaApproveOnAConsumeOnB(t *testing.T) {
	svcA, svcB, _, aid := dualReplicaFixture(t, "shared-cluster-secret")
	ctx := context.Background()

	if ok, err := svcA.Decide(ctx, aid, "approved", "op-a", "", ""); err != nil || !ok {
		t.Fatalf("A 批准失败: ok=%v err=%v", ok, err)
	}
	// B 侧 AwaitDecision：从 DB 读终态 + 本地 HMAC 推导 token（不依赖 A 的内存 waiter）
	status, token, _, err := svcB.AwaitDecision(ctx, aid)
	if err != nil || status != "approved" || token == "" {
		t.Fatalf("B 应推导出 approved+token: status=%q token=%q err=%v", status, token, err)
	}
	ok, err := svcB.ConsumeToken(ctx, aid, token)
	if err != nil || !ok {
		t.Fatalf("B 首次核销应成功: ok=%v err=%v", ok, err)
	}
	// 一次性：B 再核销失败
	ok2, err := svcB.ConsumeToken(ctx, aid, token)
	if err != nil || ok2 {
		t.Fatalf("B 二次核销应失败: ok=%v err=%v", ok2, err)
	}
	// A 侧同样无法再核销（DB 核销全局唯一）
	ok3, err := svcA.ConsumeToken(ctx, aid, token)
	if err != nil || ok3 {
		t.Fatalf("A 在 B 核销后也应失败: ok=%v err=%v", ok3, err)
	}
}

// secret 不一致（配置漂移/未同步密钥）：B 无法验签，拒绝执行。
func TestDualReplicaSecretMismatchRejects(t *testing.T) {
	svcA, _, db, aid := dualReplicaFixture(t, "secret-on-a")
	// 另起 B，secret 不同但同 DB
	svcB := NewApprovalSvc(db, eventbus.New(), time.Minute, "secret-on-b")
	ctx := context.Background()

	if ok, err := svcA.Decide(ctx, aid, "approved", "op-a", "", ""); err != nil || !ok {
		t.Fatalf("A 批准失败: ok=%v err=%v", ok, err)
	}
	_, tokenA, _, err := svcA.AwaitDecision(ctx, aid)
	if err != nil || tokenA == "" {
		t.Fatalf("A 应能推导 token: %v", err)
	}
	// B 拿 A 的 token：HMAC 不匹配 → 拒绝
	ok, err := svcB.ConsumeToken(ctx, aid, tokenA)
	if err != nil || ok {
		t.Fatalf("secret 不一致时 B 必须拒绝: ok=%v err=%v", ok, err)
	}
}

// 并发决策：同审批单 10 路并发 Decide，恰好 1 成功（条件 UPDATE 语义在共享 DB 下成立）。
func TestDualReplicaConcurrentDecide(t *testing.T) {
	svcA, svcB, _, aid := dualReplicaFixture(t, "shared-cluster-secret")
	ctx := context.Background()
	const n = 10
	type res struct {
		ok  bool
		err error
	}
	ch := make(chan res, n)
	for i := 0; i < n; i++ {
		svc := svcA
		if i%2 == 1 {
			svc = svcB
		}
		who := "op-a"
		if i%2 == 1 {
			who = "op-b"
		}
		go func(svc *ApprovalSvc, who string) {
			ok, err := svc.Decide(ctx, aid, "approved", who, "", "")
			ch <- res{ok, err}
		}(svc, who)
	}
	hits := 0
	for i := 0; i < n; i++ {
		r := <-ch
		if r.ok {
			hits++
		}
	}
	if hits != 1 {
		t.Fatalf("并发决策应恰好 1 成功，got %d", hits)
	}
}
