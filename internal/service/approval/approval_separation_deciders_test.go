package approval

// 审批分离闸的「第二审批人」判定（批次四百七十）：分离闸下候选决策人 =
// admin 角色 ∧ 未停用 ∧ ≠ 提审人（口径同 handler 面属主闸的推导）。候选集为空
// ⇒ 这张单**永远批不了**（提审人本人被决策面拒、其余 admin 不存在）⇒ 提审即拒
// （早失败），别让会话在审批窗里空转到超时。

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/oagentkit/goagent-kernel/eventbus"
	"github.com/oagentkit/goagent-kernel/protocol"
)

func deciderFixture(t *testing.T) *ApprovalSvc {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}, &model.SessionTarget{},
		&model.CaseStep{}, &model.Approval{}, &model.Event{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	return NewApprovalSvc(db, eventbus.New(), time.Minute, "test-secret")
}

func seedDecider(t *testing.T, svc *ApprovalSvc, username, role string, disabled bool) {
	t.Helper()
	u := &model.User{Username: username, Role: role}
	if disabled {
		now := time.Now()
		u.DisabledAt = &now
	}
	if err := svc.db.Create(u).Error; err != nil {
		t.Fatal(err)
	}
}

// submitBy 提审一单并把错误**返回**（不复用 separationSubmit：那个遇错即 Fatal，
// 无法断言「应被拒」）。
func submitBy(t *testing.T, svc *ApprovalSvc, caseID, creator string) (string, error) {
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
	return svc.Submit(context.Background(), sess, step, plan, 2, []byte("{}"))
}

// 分离闸开启 + 候选决策人集合为空 ⇒ 提审即拒（早失败），且文案指向真实出路。
func TestSeparationSecondDeciderRequired(t *testing.T) {
	// ① 无 admin ⇒ 无人可批 ⇒ 提审被拒，文案指向管理员。
	svc := deciderFixture(t)
	svc.SetRequireSeparateApprover(true)
	seedDecider(t, svc, "alice", auth.RoleUser, false)
	_, err := submitBy(t, svc, "case-nodecider", "alice")
	if err == nil {
		t.Fatal("无第二审批人时提审应被拒")
	}
	if !strings.Contains(err.Error(), "管理员") {
		t.Fatalf("错误文案应指向管理员出路: %v", err)
	}

	// ② 有一个未停用的 admin（且不是提审人）⇒ 放行。
	seedDecider(t, svc, "root", auth.RoleAdmin, false)
	if _, err := submitBy(t, svc, "case-withdecider", "alice"); err != nil {
		t.Fatalf("有第二审批人时提审应放行: %v", err)
	}

	// ③ 停用的 admin 不算候选（登不进来也批不了）⇒ 仍拒。
	svc2 := deciderFixture(t)
	svc2.SetRequireSeparateApprover(true)
	seedDecider(t, svc2, "alice", auth.RoleUser, false)
	seedDecider(t, svc2, "root", auth.RoleAdmin, true)
	if _, err := submitBy(t, svc2, "case-disabledadmin", "alice"); err == nil {
		t.Fatal("停用的管理员不应算候选")
	}

	// ④ 开关关闭 ⇒ 存量语义不变（无人可批也不拦，由属主闸/超时兜底）。
	svc3 := deciderFixture(t)
	seedDecider(t, svc3, "alice", auth.RoleUser, false)
	if _, err := submitBy(t, svc3, "case-switch-off", "alice"); err != nil {
		t.Fatalf("开关关闭时提审不应被拒: %v", err)
	}

	// ⑤ 机器身份会话不受本闸约束（决策由 system_policy 代批承担）。
	svc4 := deciderFixture(t)
	svc4.SetRequireSeparateApprover(true)
	if _, err := submitBy(t, svc4, "case-machine", "automation:nightly"); err != nil {
		t.Fatalf("机器身份提审不应被本闸拒: %v", err)
	}
}

// 候选口径单源：admin 角色 ∧ 未停用 ∧ ≠ 提审人。
func TestSeparationDecidersCandidates(t *testing.T) {
	ctx := context.Background()
	svc := deciderFixture(t)
	svc.SetRequireSeparateApprover(true)
	seedDecider(t, svc, "alice", auth.RoleUser, false)
	seedDecider(t, svc, "root", auth.RoleAdmin, false)
	seedDecider(t, svc, "root2", auth.RoleAdmin, false)
	seedDecider(t, svc, "off", auth.RoleAdmin, true)
	seedDecider(t, svc, "viewer1", auth.RoleViewer, false)

	names, err := svc.separationDeciders(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 2 {
		t.Fatalf("候选应为 2 名未停用 admin（停用与 viewer 不计）: %v", names)
	}
	// 提审人自己是 admin 时被排除。
	names2, err := svc.separationDeciders(ctx, "root")
	if err != nil {
		t.Fatal(err)
	}
	if len(names2) != 1 || names2[0] != "root2" {
		t.Fatalf("提审人本人应被排除: %v", names2)
	}
	// 计数口径：未停用 admin 总数（启动自检用）。
	n, err := svc.AdminDeciderCount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("可用管理员计数应为 2: %d", n)
	}
}
