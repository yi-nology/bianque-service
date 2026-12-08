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
