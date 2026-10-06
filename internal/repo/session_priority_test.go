// 派发优先级测试（批次一百九十三 R12）：creator→优先级映射语义 + 认领按优先级排序
//（低值先认领——告警风暴不挤人工交互）。
package repo_test

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func TestSessionPriorityFor(t *testing.T) {
	cases := map[string]int{
		"":                      model.SessionPriorityHuman,
		"zhangyi":               model.SessionPriorityHuman,
		"im:feishu-1":           model.SessionPriorityChannel,
		"ticket:jira-main":      model.SessionPriorityChannel,
		"alerts:webhook":        model.SessionPriorityAlert,
		"webhook:evt-1":         model.SessionPriorityWebhook,
		"automation:patrol-1":   model.SessionPriorityAutomation,
		"eval:run:7":            model.SessionPriorityAutomation,
	}
	for creator, want := range cases {
		if got := model.SessionPriorityFor(creator); got != want {
			t.Fatalf("%q: got %d want %d", creator, got, want)
		}
	}
}

func TestClaimPendingSessionsPriorityOrder(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	mk := func(sid string, priority int) {
		s := &model.Session{SessionID: sid, CaseID: sid, Entry: "incident",
			Status: model.SessionCreated, Creator: "zhangyi", Priority: priority}
		if err := repo.CreateSession(ctx, db, s); err != nil {
			t.Fatal(err)
		}
		if err := repo.AdmitSessionInput(ctx, db, &model.SessionInput{SessionID: sid, Content: "排查"}); err != nil {
			t.Fatal(err)
		}
	}
	mk("sess-low", model.SessionPriorityAlert)    // 先建但优先级低
	mk("sess-mid", model.SessionPriorityHuman)    // 后建但优先级高
	mk("sess-high", model.SessionPriorityAutomation)

	claimed, err := repo.ClaimPendingSessions(ctx, db, "worker-a", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(claimed) != 2 {
		t.Fatalf("应认领 2 条: %d", len(claimed))
	}
	if claimed[0].SessionID != "sess-mid" || claimed[1].SessionID != "sess-low" {
		t.Fatalf("认领序应按优先级（人工>告警）: %s, %s", claimed[0].SessionID, claimed[1].SessionID)
	}
}
