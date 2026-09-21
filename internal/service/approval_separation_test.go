package service

// 审批人≠提审人分离（approval.require_separate_approver）单测：approve 方向被拦（提审人
// 不得自批），reject 恒允许；提审人无身份（鉴权关闭期）不生效；开关关闭保持存量语义。

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func separationFixture(t *testing.T) *ApprovalSvc {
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
	return NewApprovalSvc(db, eventbus.New(), time.Minute, "test-secret")
}

func separationSubmit(t *testing.T, svc *ApprovalSvc, caseID, creator string) string {
	t.Helper()
	plan := &protocol.Report{
		AgentName: "自愈方案Agent", Domain: "自愈方案",
		Symptom: "检测对象：localhost。服务异常。", Conclusion: "需重启服务",
		Recommendation: &protocol.Rec{
			Action: protocol.ActionKillAndRestart, Steps: protocol.StringList{"systemctl restart demo"},
			RequiresApproval: true,
		},
		RequestType: "restart", Risk: "服务中断数秒", Rollback: "再次启动",
		Confidence: protocol.ConfidenceHigh, Summary: "重启方案", Decision: protocol.DecisionPending, Scope: "in",
	}
	sess := &model.Session{SessionID: "sess-" + caseID, CaseID: caseID, Creator: creator, Status: "waiting_approval"}
	step := &model.CaseStep{CaseID: caseID, SessionID: sess.SessionID, AgentSlug: "workflow/heal-plan", Status: "waiting_approval"}
	if err := svc.db.Create(step).Error; err != nil {
		t.Fatal(err)
	}
	id, err := svc.Submit(context.Background(), sess, step, plan, 2, []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestRequireSeparateApprover(t *testing.T) {
	ctx := context.Background()
	svc := separationFixture(t)
	svc.SetRequireSeparateApprover(true)

	// 提审人 alice 自己 approve → 403 拦截。
	id := separationSubmit(t, svc, "case-sep1", "alice")
	if _, err := svc.Decide(ctx, id, "approved", "alice", "", ""); err == nil {
		t.Fatal("提审人自批应被拒绝")
	} else {
		var be *ekiterrors.BizError
		if !errors.As(err, &be) || be.HTTPCode != 403 {
			t.Fatalf("应返回 403 语义错误: %v", err)
		}
	}
	// 其他操作者 bob approve → 放行。
	if ok, err := svc.Decide(ctx, id, "approved", "bob", "", ""); err != nil || !ok {
		t.Fatalf("他人批准应放行: ok=%v err=%v", ok, err)
	}

	// reject 方向：提审人拒绝自己的方案恒允许（deny 方向不受分离约束）。
	id2 := separationSubmit(t, svc, "case-sep2", "alice")
	if ok, err := svc.Decide(ctx, id2, "rejected", "alice", "", ""); err != nil || !ok {
		t.Fatalf("提审人 reject 应放行: ok=%v err=%v", ok, err)
	}

	// 提审人无身份（鉴权关闭期 CreatedBy 空）→ 分离不生效。
	id3 := separationSubmit(t, svc, "case-sep3", "")
	if ok, err := svc.Decide(ctx, id3, "approved", "anonymous", "", ""); err != nil || !ok {
		t.Fatalf("无身份提审不触发分离: ok=%v err=%v", ok, err)
	}

	// 开关关闭（缺省部署形态）：同一身份自批放行。
	svc4 := separationFixture(t)
	id4 := separationSubmit(t, svc4, "case-sep4", "alice")
	if ok, err := svc4.Decide(ctx, id4, "approved", "alice", "", ""); err != nil || !ok {
		t.Fatalf("开关关闭时自批应放行: ok=%v err=%v", ok, err)
	}
}
