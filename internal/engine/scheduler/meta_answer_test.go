package scheduler_test

// 元问题短路 HandleTask 集成（批次二百三十五）：实弹 sess-1008-3gfvw7ed 复现场景——
// explore 模式问「你是谁」曾被 modeDecision 无条件派巡检（ask-ops+五专科+合议 8 环节
// 产宿主机体检报告）；本组钉住「模式短路前元问题先接、粘性锚点不动、零环节直答、
// 路由台账自发」四契约。

import (
	"context"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// TestMetaExploreShortCircuit 实弹主场景：explore 模式「你是谁？」零环节直答，不再跑
// 巡检链；路由事件自发（routeInput 不经过，决策树该轮不能空白）。
func TestMetaExploreShortCircuit(t *testing.T) {
	f := newFixture(t, 30*time.Second)
	sess := newSession(t, f, "你是谁？")
	sess.ConvMode = "explore" // modeDecision 读结构体（sessionConvMode）
	if err := f.db.Model(&model.Session{}).Where("session_id = ?", sess.SessionID).
		Update("conv_mode", "explore").Error; err != nil {
		t.Fatal(err)
	}
	status, err := f.sched.HandleTask(context.Background(), sess)
	if err != nil || status != "succeeded" {
		t.Fatalf("期望 succeeded, got %s err=%v", status, err)
	}
	_, steps, err := f.sessions.Get(context.Background(), sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 0 {
		t.Fatalf("元问题零环节（旧形态巡检链 8 环节）: %d", len(steps))
	}
	got, _, err := f.sessions.Get(context.Background(), sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.FinalReport, "扁鹊") {
		t.Fatalf("直答应含平台身份: %s", got.FinalReport)
	}
	evs, err := repo.ListEventsByType(context.Background(), f.db, sess.SessionID, eventbus.EventIntentRouted, 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range evs {
		if strings.Contains(string(ev.Payload), `"meta"`) {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("元问题轮应自发 intent_routed（payload.meta）留痕")
	}
}

// TestMetaKeepsPinnedAnchor 粘性会话问一句「你是谁」不丢锚（updatePinned 在 routeInput
// 内，本面先于它——锚点不读不写，下一轮照旧粘性直派）。
func TestMetaKeepsPinnedAnchor(t *testing.T) {
	f := newFixture(t, 30*time.Second)
	sess := newSession(t, f, "你是谁")
	sess.PinnedExpert = "platform/ask-ops"
	if err := f.db.Model(&model.Session{}).Where("session_id = ?", sess.SessionID).
		Update("pinned_expert", "platform/ask-ops").Error; err != nil {
		t.Fatal(err)
	}
	status, err := f.sched.HandleTask(context.Background(), sess)
	if err != nil || status != "succeeded" {
		t.Fatalf("期望 succeeded, got %s err=%v", status, err)
	}
	fresh, err := repo.GetSession(context.Background(), f.db, sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.PinnedExpert != "platform/ask-ops" {
		t.Fatalf("粘性锚点不应被动: %q", fresh.PinnedExpert)
	}
	_, steps, err := f.sessions.Get(context.Background(), sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 0 {
		t.Fatalf("元问题零环节: %d", len(steps))
	}
}

// TestMetaWebsearchConfiguredStillDirect 配了检索后端时元问题仍直答——不被 TargetSelf
// 的 websearch 改派吃掉（拿「你是谁」去公开资料调研是错域）。
func TestMetaWebsearchConfiguredStillDirect(t *testing.T) {
	f := newFixture(t, 30*time.Second)
	svc := &stubSearch{}
	sched := f.newSchedWithSearch(t, svc)
	sess := newSession(t, f, "你是谁？")
	status, err := sched.HandleTask(context.Background(), sess)
	if err != nil || status != "succeeded" {
		t.Fatalf("期望 succeeded, got %s err=%v", status, err)
	}
	_, steps, err := f.sessions.Get(context.Background(), sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 0 {
		t.Fatalf("元问题不应派 websearch 环节: %+v", steps)
	}
}
