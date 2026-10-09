package scheduler_test

// 寒暄客套短路 HandleTask 集成（批次二百六十一）：实弹 sess-1010-akyekwwv 复现场景——
// 一句「你好啊」曾落 P5 自答收配置键行话机械报告（H2 调度 Agent 标题+置信度+内部小结）。
// 本组钉住「模式短路前寒暄先接、零环节直答、话术用户视角、引导声位轻装、路由台账自发」五契约。

import (
	"context"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// TestChitchatExploreShortCircuit 实弹主场景：explore 模式「你好啊」零环节直答回礼，
// 不再跑巡检链（模式短路对输入零判定，同元问题实弹根源）。
func TestChitchatExploreShortCircuit(t *testing.T) {
	f := newFixture(t, 30*time.Second)
	sess := newSession(t, f, "你好啊")
	sess.ConvMode = "explore"
	if err := f.db.Model(&model.Session{}).Where("session_id = ?", sess.SessionID).
		Update("conv_mode", "explore").Error; err != nil {
		t.Fatal(err)
	}
	status, err := f.sched.HandleTask(context.Background(), sess)
	if err != nil || status != "succeeded" {
		t.Fatalf("期望 succeeded, got %s err=%v", status, err)
	}
	got, steps, err := f.sessions.Get(context.Background(), sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 0 {
		t.Fatalf("寒暄零环节（旧形态巡检链多环节）: %d", len(steps))
	}
	// 话术用户视角：回礼+能力引导在面，配置键行话与报告骨架噪声不在面。
	for _, want := range []string{"你好", "扁鹊"} {
		if !strings.Contains(got.FinalReport, want) {
			t.Fatalf("直答应含回礼与平台身份(%q): %s", want, got.FinalReport)
		}
	}
	for _, ban := range []string{"websearch.base_url", "SearXNG", "置信度", "运维任务调度Agent", "P5 自答"} {
		if strings.Contains(got.FinalReport, ban) {
			t.Fatalf("引导声位轻装+话术人话化：不应含 %q: %s", ban, got.FinalReport)
		}
	}
	evs, err := repo.ListEventsByType(context.Background(), f.db, sess.SessionID, eventbus.EventIntentRouted, 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range evs {
		if strings.Contains(string(ev.Payload), `"chitchat"`) {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("寒暄轮应自发 intent_routed（payload.chitchat）留痕")
	}
}

// TestChitchatNotForComposite 带运维诉求的复合句不被寒暄面劫走（宁可放过不可错杀）：
// 「你好，顺便检查内存」照走既有路由（本机词面消解+诊断编排），非零环节直答。
func TestChitchatNotForComposite(t *testing.T) {
	f := newFixture(t, 30*time.Second)
	sess := newSession(t, f, "你好，顺便检查本机内存")
	status, err := f.sched.HandleTask(context.Background(), sess)
	if err != nil || status != "succeeded" {
		t.Fatalf("期望 succeeded, got %s err=%v", status, err)
	}
	got, _, err := f.sessions.Get(context.Background(), sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got.FinalReport, "你好！我是扁鹊") {
		t.Fatalf("复合句不应出寒暄直答: %s", got.FinalReport)
	}
}
