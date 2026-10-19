// 路由轨道观察单测（批次二百四十一 R3 看板数据源）：intent_routed 事件按 track 分布、
// clarify/arbitrated/fallback 纠偏信号计数、无 track 存量归 no_track、命中层分布降序
// 与同分字典序确定性。
package overview

import (
	"context"
	"testing"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func seedIntentRouted(t *testing.T, db *gorm.DB, payload map[string]any) {
	t.Helper()
	ev := &model.Event{
		SessionID: "s-route", Type: "intent_routed", Level: "info",
		Payload: repo.MustPayload(payload), CreatedAt: time.Now().Add(-time.Hour),
	}
	if err := db.Create(ev).Error; err != nil {
		t.Fatal(err)
	}
}

func TestRouteStats(t *testing.T) {
	ov, _, db := newOverviewFixture(t)
	// 确定性轨 2 条（仲裁翻案 1 + 反问挂起 1）；通用轨 2 条（llm + fallback）；
	// 无 track 存量 2 条。source 键：llm×2、keyword/fallback/semantic/""各 1。
	seedIntentRouted(t, db, map[string]any{"target": "specialists/load-analysis", "source": "llm", "priority": "P1", "track": "deterministic", "arbitrated": true})
	seedIntentRouted(t, db, map[string]any{"target": "workflow/system-patrol", "source": "keyword", "priority": "P2", "track": "deterministic", "clarify": "目标主机不明"})
	seedIntentRouted(t, db, map[string]any{"target": "platform/generalist", "source": "llm", "priority": "P3", "track": "general"})
	seedIntentRouted(t, db, map[string]any{"target": "self", "source": "fallback", "priority": "P5", "track": "general"})
	seedIntentRouted(t, db, map[string]any{"target": "specialists/io-analysis", "source": "semantic", "priority": "P1"})
	seedIntentRouted(t, db, map[string]any{"target": "", "source": ""})

	got := ov.routeStats(context.Background(), time.Now().AddDate(0, 0, -7), "")
	if got == nil {
		t.Fatal("routeStats 取数失败返回 nil")
	}
	if got.Total != 6 {
		t.Fatalf("total=%d want 6", got.Total)
	}
	if got.Deterministic != 2 || got.General != 2 || got.NoTrack != 2 {
		t.Fatalf("轨道分布 det=%d gen=%d no=%d want 2/2/2", got.Deterministic, got.General, got.NoTrack)
	}
	if want := 2.0 / 6.0 * 100; !(want-0.01 <= got.GeneralRate && got.GeneralRate <= want+0.01) {
		t.Fatalf("general_rate=%v want %v±0.01", got.GeneralRate, want)
	}
	if got.Clarify != 1 || got.Arbitrated != 1 || got.Fallback != 1 {
		t.Fatalf("纠偏信号 clarify=%d arbitrated=%d fallback=%d want 1/1/1", got.Clarify, got.Arbitrated, got.Fallback)
	}
	// 命中层分布：llm=2 居首；四同分键（各 1）按字典序 fallback<keyword<semantic<unknown。
	if len(got.Sources) != 5 {
		t.Fatalf("sources 键数=%d want 5: %v", len(got.Sources), got.Sources)
	}
	if got.Sources[0].Source != "llm" || got.Sources[0].N != 2 {
		t.Fatalf("sources 首位=%v want llm=2", got.Sources[0])
	}
	for i, want := range []string{"fallback", "keyword", "semantic", "unknown"} {
		if got.Sources[i+1].Source != want {
			t.Fatalf("sources[%d]=%s want %s（全序=%v）", i+1, got.Sources[i+1].Source, want, got.Sources)
		}
	}
}
