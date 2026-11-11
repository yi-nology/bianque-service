package session

// Fork 准入单源回归（2026-10-03 会话平面审计）：Fork 此前绕过配额闸与审批分离钳制
// ——分享只读持有者可零配额分叉并继承 auto/full 模式。两闸现在经 admitSessionPolicy
// 对 Create/Fork 同源生效。

import (
	"context"
	"errors"
	identity "git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/yi-nology/goagent-kernel/policy"
)

func TestForkEnforcesQuotaGate(t *testing.T) {
	refuse := false
	calls := 0
	svc := newIsoSvc(t, true, func(v identity.Viewer) error {
		calls++
		if refuse {
			return errors.New("配额已尽")
		}
		return nil
	})
	ctx := context.Background()
	src, err := svc.Create(ctx, "incident", "原始探针", "web-1", "", "", "", "", "alice", vAlice)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("Create 应过配额闸, calls=%d", calls)
	}
	// 属主 fork：配额照扣（此前 fork 完全绕行）。
	if _, err := svc.Fork(ctx, src.SessionID, "", vAlice); err != nil {
		t.Fatalf("有配额 fork 应成功: %v", err)
	}
	if calls != 2 {
		t.Fatalf("Fork 应过配额闸, calls=%d", calls)
	}
	// 配额尽：fork 被拒——分享只读持有者无法再零配额白嫖编排。
	refuse = true
	if _, err := svc.Fork(ctx, src.SessionID, "", vAlice); err == nil {
		t.Fatal("配额尽的 fork 应被拒绝")
	}
	if calls != 3 {
		t.Fatalf("被拒 fork 也应先过闸, calls=%d", calls)
	}
}

func TestForkClampsPolicyModeUnderSeparation(t *testing.T) {
	svc := newIsoSvc(t, true, nil)
	svc.SetEnforceHumanConfirm(true) // approval.require_separate_approver
	ctx := context.Background()
	// 源会话为机器身份（不受钳制）+ full 模式：人 fork 不得继承。
	src, err := svc.Create(ctx, "incident", "自动处置", "web-1", "", "", string(policy.ModeFull),
		"",
		model.CreatorAutomation+"42", identity.Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	if src.PolicyMode != string(policy.ModeFull) {
		t.Fatalf("机器源会话应保留 full, got %s", src.PolicyMode)
	}
	// 机创源会话仅 admin 可见（canView）；admin 身份 creator 非机器前缀，钳制照样生效。
	fk, err := svc.Fork(ctx, src.SessionID, "", vAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if fk.PolicyMode != string(policy.ModeConfirm) {
		t.Fatalf("人 fork 机器 full 会话应被钳制回 confirm（分离开关不得从 fork 侧绕过）, got %s", fk.PolicyMode)
	}
}
