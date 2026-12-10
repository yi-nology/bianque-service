package events

// payload_more_test.go —— 0.23 批次新增构造器的覆盖清偿（存量覆盖率清欠，
// PHASE2_PLAN §6）：每构造器的 Type/Level/Payload 逐键断言 + 白名单副本的
// 改不到语义。

import (
	"reflect"
	"testing"

	"github.com/yi-nology/goagent-kernel/eventbus"
)

// TestPayloadConstructors23 0.23 新增事件构造器逐键断言（覆盖清欠）。
func TestPayloadConstructors23(t *testing.T) {
	t.Run("NoWaitBlocked", func(t *testing.T) {
		ev := NoWaitBlocked("expert-a", "terminalx", "sleep", "duration", "sleep 60")
		if ev.Type != KindNoWaitBlocked || ev.Level != LevelWarn {
			t.Fatalf("kind/level 不符: %+v", ev)
		}
		for k, want := range map[string]any{
			"agent": "expert-a", "tool": "terminalx", "kind": "sleep",
			"param": "duration", "value": "sleep 60",
		} {
			if got := ev.Payload[k]; got != want {
				t.Fatalf("payload[%s]=%v want %v", k, got, want)
			}
		}
		// 脱敏边界：刻意不带 args 原文。
		if _, has := ev.Payload["args"]; has {
			t.Fatal("NoWaitBlocked 不得携带 args 原文（观测面不是取证面）")
		}
	})

	t.Run("EffectAlert", func(t *testing.T) {
		ev := EffectAlert("threshold", "eff-1", "claim_failed", "warn", 3, 2, "boom")
		if ev.Type != KindEffectAlert || ev.Level != "warn" {
			t.Fatalf("kind/level 不符: %+v", ev)
		}
		if ev.Payload["effect_id"] != "eff-1" {
			t.Fatalf("键名应为 effect_id（避让键名面脱敏）: %v", ev.Payload)
		}
		if ev.Payload["failures"] != 3 || ev.Payload["parked"] != 2 || ev.Payload["last_error"] != "boom" {
			t.Fatalf("计数面不符: %v", ev.Payload)
		}
	})

	t.Run("TurnEndedResumed", func(t *testing.T) {
		ev := TurnEndedResumed("cancel", "process_restart")
		if ev.Type != eventbus.EventTurnEnded || ev.Level != LevelWarn {
			t.Fatalf("kind/level 不符: %+v", ev)
		}
		if ev.Payload["status"] != "failed" || ev.Payload["resumed"] != true || ev.Payload["cause"] != "process_restart" {
			t.Fatalf("中断续跑收口口径不符: %v", ev.Payload)
		}
	})

	t.Run("SessionPausedResumed", func(t *testing.T) {
		paused := SessionPaused()
		if paused.Type != KindSessionPaused || paused.Payload["status"] != "paused" {
			t.Fatalf("SessionPaused 不符: %+v", paused)
		}
		resumed := SessionResumed()
		if resumed.Type != KindSessionResumed || resumed.Payload["status"] != "running" {
			t.Fatalf("SessionResumed 不符: %+v", resumed)
		}
	})

	t.Run("ApprovalReworkRequested", func(t *testing.T) {
		ev := ApprovalReworkRequested("ap-1", "plan", "alice", "改方案")
		if ev.Type != KindApprovalReworkRequested || ev.Level != LevelWarn {
			t.Fatalf("kind/level 不符: %+v", ev)
		}
		if ev.Payload["approval_id"] != "ap-1" || ev.Payload["target_node"] != "plan" ||
			ev.Payload["by"] != "alice" || ev.Payload["note"] != "改方案" {
			t.Fatalf("退回面不符: %v", ev.Payload)
		}
	})

	t.Run("ChainRouteDecided", func(t *testing.T) {
		ev := ChainRouteDecided("workflow/x", "n1",
			[]string{"c1", "default"}, []string{"c1"}, []string{"default"}, []string{})
		if ev.Type != KindChainRouteDecided || ev.Level != LevelInfo {
			t.Fatalf("kind/level 不符: %+v", ev)
		}
		if !reflect.DeepEqual(ev.Payload["selected"], []string{"c1"}) ||
			!reflect.DeepEqual(ev.Payload["ports"], []string{"c1", "default"}) {
			t.Fatalf("路由清单不符: %v", ev.Payload)
		}
	})
}

// TestReportFrameKinds 白名单副本「改不到」：调用方改写返回切片不得影响本表
// （repo 级下推的消费形态契约）。
func TestReportFrameKinds(t *testing.T) {
	first := ReportFrameKinds()
	if len(first) == 0 {
		t.Fatal("报告档白名单不应为空")
	}
	first[0] = "mutated"
	second := ReportFrameKinds()
	if second[0] == "mutated" {
		t.Fatal("ReportFrameKinds 应返回副本（调用方改不到本表）")
	}
	if !reflect.DeepEqual(first[1:], second[1:]) {
		t.Fatal("副本内容应与本表一致")
	}
}
