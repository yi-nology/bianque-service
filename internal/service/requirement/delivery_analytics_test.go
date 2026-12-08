package requirement

// 交付分析口径：四段漏斗（需求/派发/执行成功/交付）+ 负责人/来源/工作流下钻 + 明细。
import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestDeliveryAnalytics(t *testing.T) {
	svc, db, ctx := svcFixture(t)
	rows := []model.Requirement{
		{Title: "已交付需求", Owner: "alice", Status: model.ReqStatusDone, DeliveryState: model.ReqDeliveryDelivered,
			SourceType: "manual", ChainSlug: "workflow/custom/a", Creator: "alice"},
		{Title: "进行中需求", Owner: "alice", Status: model.ReqStatusInProgress,
			SourceType: "webhook", ChainSlug: "workflow/custom/a", Creator: "alice"},
		{Title: "未派发需求", Owner: "bob", Status: model.ReqStatusOpen,
			SourceType: "manual", Creator: "bob"},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	// 需求 1/2 有回链会话；需求 3 无。
	sessions := []model.Session{
		{SessionID: "s1", CaseID: "c1", Status: model.SessionSucceeded, RequirementID: "1", Creator: "alice"},
		{SessionID: "s2", CaseID: "c2", Status: model.SessionFailed, RequirementID: "2", Creator: "alice"},
	}
	for i := range sessions {
		if err := db.Create(&sessions[i]).Error; err != nil {
			t.Fatal(err)
		}
	}

	a, err := svc.DeliveryAnalytics(ctx, viewer("root", true), 30)
	if err != nil {
		t.Fatal(err)
	}
	if a.Funnel.Total != 3 || a.Funnel.Dispatched != 2 || a.Funnel.Succeeded != 1 || a.Funnel.Delivered != 1 {
		t.Fatalf("漏斗口径不符: %+v", a.Funnel)
	}
	if len(a.ByOwner) != 2 {
		t.Fatalf("负责人两行（alice/bob）: %+v", a.ByOwner)
	}
	if len(a.BySource) != 2 || len(a.ByChain) != 1 {
		t.Fatalf("来源/工作流下钻不符: %+v %+v", a.BySource, a.ByChain)
	}
	if len(a.Details) != 3 {
		t.Fatalf("明细应 3 行: %+v", a.Details)
	}
	// 普通用户只看自己（creator）需求。
	alice, err := svc.DeliveryAnalytics(ctx, viewer("alice", false), 30)
	if err != nil {
		t.Fatal(err)
	}
	if alice.Funnel.Total != 2 || alice.Funnel.Dispatched != 2 {
		t.Fatalf("alice 作用域不符: %+v", alice.Funnel)
	}
	bob, err := svc.DeliveryAnalytics(ctx, viewer("bob", false), 30)
	if err != nil {
		t.Fatal(err)
	}
	if bob.Funnel.Total != 1 || bob.Funnel.Dispatched != 0 {
		t.Fatalf("bob 作用域不符: %+v", bob.Funnel)
	}
}

func TestDeliveryAnalyticsWindowAndEdges(t *testing.T) {
	svc, db, ctx := svcFixture(t)
	// 空窗口：零漏斗、空下钻（不是 nil）。
	empty, err := svc.DeliveryAnalytics(ctx, viewer("root", true), 0)
	if err != nil {
		t.Fatal(err)
	}
	if empty.Days != 30 || empty.Funnel.Total != 0 || empty.ByOwner == nil || empty.Details == nil {
		t.Fatalf("空窗口/缺省天数不符: %+v", empty)
	}
	// 天数夹取：1..365 之外回落 30。
	for _, d := range []int{-1, 9999} {
		a, err := svc.DeliveryAnalytics(ctx, viewer("root", true), d)
		if err != nil || a.Days != 30 {
			t.Fatalf("days=%d 应夹回 30: %+v err=%v", d, a, err)
		}
	}
	if a, err := svc.DeliveryAnalytics(ctx, viewer("root", true), 7); err != nil || a.Days != 7 {
		t.Fatalf("days=7 应保留: %+v err=%v", a, err)
	}

	// 55 条：验明细截断 50 + 未指派/重开/无链分支；最后一条更新时间最新。
	for i := 0; i < 55; i++ {
		r := model.Requirement{Title: "批" + string(rune('A'+i%26)), Status: model.ReqStatusOpen,
			SourceType: "manual", Creator: "alice"}
		if i == 0 {
			r.DeliveryState = model.ReqDeliveryReopened
			r.Status = model.ReqStatusInProgress
		}
		if i == 1 {
			r.Owner = "bob" // 只有一行指派，其余落「未指派」
		}
		if err := db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}
	full, err := svc.DeliveryAnalytics(ctx, viewer("root", true), 30)
	if err != nil {
		t.Fatal(err)
	}
	if full.Funnel.Total != 55 || full.Funnel.Reopened != 1 {
		t.Fatalf("总量/重开口径不符: %+v", full.Funnel)
	}
	if len(full.Details) != 50 {
		t.Fatalf("明细应截断 50: %d", len(full.Details))
	}
	if len(full.ByChain) != 0 {
		t.Fatalf("未绑链不应进工作流下钻: %+v", full.ByChain)
	}
	var unassigned bool
	for _, o := range full.ByOwner {
		if o.Owner == "未指派" && o.InProgress == 1 {
			unassigned = true
		}
	}
	if !unassigned {
		t.Fatalf("未指派/进行中聚合不符: %+v", full.ByOwner)
	}
}
