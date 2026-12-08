package requirement

// 读面小判据（0.20 补：requirement 包覆盖率越新包下限 70%）：
// Get 归属可见（属主/他人 404）、Board 状态计数、RunStates 优先级与空输入。

import (
	"testing"

	"github.com/oekit/gormx/tenant"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestRequirementReadFaces(t *testing.T) {
	svc, db, ctx := svcFixture(t)
	row := &model.Requirement{Title: "读面", Status: model.ReqStatusInProgress, SourceType: "manual", Creator: "alice"}
	if err := db.Create(row).Error; err != nil {
		t.Fatal(err)
	}
	sess := &model.Session{SessionID: "s1", CaseID: "c1", Status: "running", RequirementID: "1", Creator: "alice"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}

	aliceCtx := tenant.NewContext(ctx, "alice")
	got, ids, err := svc.Get(aliceCtx, uint64(row.ID), viewer("alice", false))
	if err != nil || got == nil || len(ids) != 1 || ids[0] != "s1" {
		t.Fatalf("属主 Get 不符: %+v ids=%v err=%v", got, ids, err)
	}
	if _, _, err := svc.Get(tenant.NewContext(ctx, "bob"), uint64(row.ID), viewer("bob", false)); err == nil {
		t.Fatal("他人 Get 应 404")
	}

	counts, err := svc.Board(aliceCtx, viewer("root", true))
	if err != nil || counts[model.ReqStatusInProgress] != 1 {
		t.Fatalf("Board 计数不符: %+v err=%v", counts, err)
	}

	states, err := svc.RunStates(ctx, []string{"1"})
	if err != nil || states["1"] != "running" {
		t.Fatalf("RunStates 不符: %+v err=%v", states, err)
	}
	if empty, err := svc.RunStates(ctx, nil); err != nil || len(empty) != 0 {
		t.Fatalf("RunStates 空输入应空映射: %+v err=%v", empty, err)
	}
}
