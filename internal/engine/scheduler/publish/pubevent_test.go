package publish

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
)

// PubEvent 必须是 Pub 的薄封装：类型/档位/载荷三段原样透传，
// 不许在中间改写（改写会让「构造器是唯一载荷生产者」的承诺失效）。
func TestPubEventForwardsVerbatim(t *testing.T) {
	var got []struct {
		typ, level string
		payload    map[string]any
	}
	// 钩子返回 true ⇒ 吞掉本次发布：本用例只验「三段原样透传」，
	// 不必（也不该）连带把落库 + 广播拉进判据面。
	p := &Publisher{testHookPub: func(typ, level string, payload map[string]any) bool {
		got = append(got, struct {
			typ, level string
			payload    map[string]any
		}{typ, level, payload})
		return true
	}}
	step := uint64(7)
	tests := []struct {
		name string
		ev   events.Event
	}{
		{"step_finished", events.StepFinished("devops", "ok")},
		{"tool_result", events.ToolResult("devops", "k8s_get", "ok", events.ToolResultOpts{})},
		{"text_delta", events.TextDelta("devops", 2, 9, "片")},
	}
	for _, c := range tests {
		t.Run(c.name, func(t *testing.T) {
			got = nil
			p.PubEvent("s", "c", &step, c.ev)
			if len(got) != 1 {
				t.Fatalf("应发布 1 次，实际 %d", len(got))
			}
			if got[0].typ != c.ev.Type || got[0].level != c.ev.Level {
				t.Fatalf("类型/档位被改写：%q/%q，期望 %q/%q", got[0].typ, got[0].level, c.ev.Type, c.ev.Level)
			}
			if len(got[0].payload) != len(c.ev.Payload) {
				t.Fatalf("载荷被改写：%v，期望 %v", got[0].payload, c.ev.Payload)
			}
		})
	}
}
