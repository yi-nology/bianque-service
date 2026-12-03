// 模板绑定 + 自动派发 LOOP（M4 模板市场，spec §6.3）判据：
//   - 绑定模板创建 ⇒ 自动建 chain 会话并回链（open→in_progress，运行态由会话派生）；
//   - 派发失败不回滚需求行（返回 dispatch_error 可重试）；
//   - 模板不可见/停用 ⇒ 落行前拒（不产生半成品需求）；
//   - 手动（重新）派发：空 slug 用绑定值/未绑定 400；非空换绑并回写。
package requirement

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/oekit/gormx/tenant"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

// chainSeam 装配一次派发缝（可见恒过；run 落会话并记录调用）。
func chainSeam(t *testing.T, svc *RequirementSvc, db *gorm.DB, calls *[][2]string, fail error) {
	t.Helper()
	svc.SetChainDispatch(
		func(ctx context.Context, slug, input, host, by string) (string, error) {
			*calls = append(*calls, [2]string{slug, input})
			if fail != nil {
				return "", fail
			}
			sess := &model.Session{SessionID: "sess-loop-" + slug, CaseID: "c-" + slug, Status: "created", Creator: by}
			if err := db.WithContext(ctx).Create(sess).Error; err != nil {
				return "", err
			}
			return sess.SessionID, nil
		},
		func(ctx context.Context, slug string, v identity.Viewer) error { return nil },
	)
}

func TestChainBoundCreateDispatchesAndLinks(t *testing.T) {
	svc, db, ctx := svcFixture(t)
	v := viewer("alice", false)
	ctx = tenant.NewContext(ctx, "alice")
	var calls [][2]string
	chainSeam(t, svc, db, &calls, nil)

	row, dispatchErr, err := svc.Create(ctx, "磁盘告警模板化", "high", "", "", "workflow/custom/disk", v)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if dispatchErr != "" {
		t.Fatalf("自动派发应成功，dispatchErr=%q", dispatchErr)
	}
	if row.ChainSlug != "workflow/custom/disk" {
		t.Fatalf("chain_slug 未落行: %+v", row)
	}
	if len(calls) != 1 || calls[0][0] != "workflow/custom/disk" || calls[0][1] != "磁盘告警模板化" {
		t.Fatalf("派发参数不符: %+v", calls)
	}
	var sess model.Session
	if err := db.WithContext(tenant.WithoutScope(context.Background())).First(&sess, "session_id = ?", "sess-loop-workflow/custom/disk").Error; err != nil {
		t.Fatal(err)
	}
	if sess.RequirementID != fmt.Sprintf("%d", row.ID) {
		t.Fatalf("会话未回链需求: requirement_id=%q want %d", sess.RequirementID, row.ID)
	}
	fresh, err := repo.GetRequirement(tenant.WithoutScope(ctx), db, uint64(row.ID))
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Status != model.ReqStatusInProgress {
		t.Fatalf("自动派发后需求应 in_progress，实际 %s", fresh.Status)
	}
}

func TestChainBoundCreateDispatchFailureStillCreates(t *testing.T) {
	svc, db, ctx := svcFixture(t)
	v := viewer("alice", false)
	ctx = tenant.NewContext(ctx, "alice")
	var calls [][2]string
	chainSeam(t, svc, db, &calls, fmt.Errorf("链模板已停用"))

	row, dispatchErr, err := svc.Create(ctx, "派发失败仍建需求", "", "", "", "workflow/custom/disk", v)
	if err != nil {
		t.Fatalf("create 不应因派发失败而失败: %v", err)
	}
	if row.ID == 0 || !strings.Contains(dispatchErr, "链模板已停用") {
		t.Fatalf("应返回 dispatch_error 且需求已落行: row=%+v err=%q", row, dispatchErr)
	}
	fresh, _ := repo.GetRequirement(tenant.WithoutScope(ctx), db, uint64(row.ID))
	if fresh == nil || fresh.Status != model.ReqStatusOpen {
		t.Fatalf("派发失败不应推进状态: %+v", fresh)
	}
}

func TestChainVisibleRejectionBlocksCreate(t *testing.T) {
	svc, db, ctx := svcFixture(t)
	v := viewer("alice", false)
	ctx = tenant.NewContext(ctx, "alice")
	svc.SetChainDispatch(
		func(ctx context.Context, slug, input, host, by string) (string, error) { return "s", nil },
		func(ctx context.Context, slug string, v identity.Viewer) error {
			return fmt.Errorf("工作流模板不存在或不可见: %s", slug)
		},
	)
	if _, _, err := svc.Create(ctx, "绑不可见模板", "", "", "", "secret/other-team", v); err == nil {
		t.Fatal("不可见模板应在落行前拒绝")
	}
	var n int64
	if err := db.Model(&model.Requirement{}).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("被拒的绑定不得落需求行，实际 %d 行", n)
	}
}

func TestDispatchManualReuseAndRebind(t *testing.T) {
	svc, db, ctx := svcFixture(t)
	v := viewer("alice", false)
	ctx = tenant.NewContext(ctx, "alice")
	var calls [][2]string
	chainSeam(t, svc, db, &calls, nil)

	row, _, err := svc.Create(ctx, "未绑定需求", "", "", "", "", v)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Dispatch(ctx, uint64(row.ID), "", "", "", v); err == nil || !strings.Contains(err.Error(), "未绑定") {
		t.Fatalf("未绑定且未指定模板应 400: %v", err)
	}
	sessID, fresh, err := svc.Dispatch(ctx, uint64(row.ID), "workflow/custom/a", "自定义输入", "", v)
	if err != nil || sessID == "" {
		t.Fatalf("手动派发: sess=%q err=%v", sessID, err)
	}
	if fresh.ChainSlug != "workflow/custom/a" || fresh.Status != model.ReqStatusInProgress {
		t.Fatalf("手动派发应回写绑定并推进状态: %+v", fresh)
	}
	if calls[len(calls)-1] != [2]string{"workflow/custom/a", "自定义输入"} {
		t.Fatalf("input 覆盖未生效: %+v", calls)
	}
	// 换绑：非空 slug 覆盖既有绑定
	if _, fresh2, err := svc.Dispatch(ctx, uint64(row.ID), "workflow/custom/b", "", "", v); err != nil {
		t.Fatalf("换绑派发: %v", err)
	} else if fresh2.ChainSlug != "workflow/custom/b" {
		t.Fatalf("换绑未回写: %+v", fresh2)
	}
}
