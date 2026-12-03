// filter_test.go —— 报告帧白名单的**单源**契约钉（批C1）。
//
// 白名单此前散在消费端各写各的（extapi/report 侧各自 switch），本包落
// AllowReportFrame 单源后，turn_started/report_delta/step_finished/turn_ended
// 四帧的收录面只有这一处判据——extapi（批C2）经 AllowExtAPIFrame 复用同一张表。
//
// 变异验证：
//   - AllowReportFrame 放行表加/删一类 → 本用例红；
//   - AllowExtAPIFrame 的 reportOnly 语义反转（text_delta 恒放行）→ 本用例红。
package events_test

import (
	"testing"

	"github.com/yi-nology/goagent-kernel/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
)

// TestEventsFramesAllowReportFrame 报告档帧白名单：仅放行 turn_started /
// report_delta / step_finished / turn_ended 四帧（字面量独立断言，不引用
// 白名单实现自身的常量集合——用例与实现互证而非同义反复）。
func TestEventsFramesAllowReportFrame(t *testing.T) {
	allowed := map[string]bool{
		"turn_started":  true,
		"report_delta":  true,
		"step_finished": true,
		"turn_ended":    true,
	}
	for typ := range allowed {
		if !events.AllowReportFrame(typ) {
			t.Fatalf("报告帧白名单应放行 %q", typ)
		}
	}
	// 白名单外一概拦下：流式增量（text/reasoning）、工具面（tool_call/tool_result）、
	// 环节头（step_started）、审批卡、会话生命周期、本仓自有类型与未知串。
	blocked := []string{
		"text_delta", "reasoning_delta",
		"tool_call", "tool_result",
		"step_started",
		"approval_requested",
		"session_created",
		events.KindExecutionError, events.KindSchemaViolation,
		"", "totally_unknown",
	}
	for _, typ := range blocked {
		if events.AllowReportFrame(typ) {
			t.Fatalf("报告帧白名单不应放行 %q", typ)
		}
	}
	// 断言表与上游常量值互证：上游若改值（如 turn_started 改名），字面量表即红——
	// 显形改值行为而非静默放行错帧。
	for _, typ := range []string{
		eventbus.EventTurnStarted, eventbus.EventReportDelta,
		eventbus.EventStepFinished, eventbus.EventTurnEnded,
	} {
		if !allowed[typ] {
			t.Fatalf("上游常量值 %q 不在用例白名单字面量表内（上游改值？）", typ)
		}
	}
}

// TestEventsFramesAllowExtAPIFrame extapi 帧闸（批C2 消费面，本批先落单源）：
// 报告四帧恒放行（复用 AllowReportFrame）；text_delta 仅非 reportOnly 放行；
// 其余（工具面/未知）任何形态都拦。
func TestEventsFramesAllowExtAPIFrame(t *testing.T) {
	for _, typ := range []string{
		"turn_started", "report_delta", "step_finished", "turn_ended",
	} {
		if !events.AllowExtAPIFrame(typ, true) {
			t.Fatalf("AllowExtAPIFrame reportOnly=true 应放行报告帧 %q", typ)
		}
		if !events.AllowExtAPIFrame(typ, false) {
			t.Fatalf("AllowExtAPIFrame reportOnly=false 应放行报告帧 %q", typ)
		}
	}
	if !events.AllowExtAPIFrame("text_delta", false) {
		t.Fatal("AllowExtAPIFrame reportOnly=false 应放行 text_delta")
	}
	if events.AllowExtAPIFrame("text_delta", true) {
		t.Fatal("AllowExtAPIFrame reportOnly=true 应拦 text_delta")
	}
	for _, typ := range []string{"tool_call", "tool_result", "approval_requested", "", "unknown_frame"} {
		if events.AllowExtAPIFrame(typ, false) || events.AllowExtAPIFrame(typ, true) {
			t.Fatalf("AllowExtAPIFrame 不应放行 %q（任一 reportOnly 形态）", typ)
		}
	}
}
