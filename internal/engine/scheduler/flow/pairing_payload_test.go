package flow

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
)

// TestToolEventPayloadCarriesNativeCallID 事件面键形态判据钉（批673）：
// tool_call/tool_result 载荷的 call_id=**原生调用 ID**（会话级全局唯一——kernel
// watchdog 配对键契约 issue #336）；展示序号 t1..tN 是环节内作用域，挪 display_id
// 附加键。跨环节同展示号在 native 键下不再触发 watchdog duplicate 假阳（批671
// 回归实弹：workflow 多环节会话 20 条假阳泄漏）。
func TestToolEventPayloadCarriesNativeCallID(t *testing.T) {
	p1 := newToolPairer()
	d1 := p1.call("loopc-aaa", "ask-ops.probe_host", "dg1")
	if d1 != "t1" {
		t.Fatalf("展示序号仍应是环节内 t1，got %s", d1)
	}
	evt := events.ToolCall("agent", 1, "ask-ops.probe_host", nativeOr("loopc-aaa", d1), "{}")
	evt.Payload["display_id"] = d1
	if evt.Payload["call_id"] != "loopc-aaa" {
		t.Fatalf("tool_call 载荷 call_id 必须是原生唯一 ID，got %v", evt.Payload["call_id"])
	}
	if evt.Payload["display_id"] != "t1" {
		t.Fatalf("display_id 应保留展示序号，got %v", evt.Payload["display_id"])
	}

	// 原生 ID 线程：result 配对后 Native 带出，载荷 call_id 同源。
	opt := events.ToolResultOpts{}
	// lastDisplay 是只读反查但必须在 result 消费配对**之前**取（与 steps_llm 同序）。
	opt.DisplayCallID = p1.lastDisplay("loopc-aaa", "ask-ops.probe_host")
	pc, ok := p1.result("loopc-aaa", "ask-ops.probe_host")
	if !ok || pc.Native != "loopc-aaa" {
		t.Fatalf("result 应按 native 配对并带出 Native，ok=%v native=%v", ok, pc.Native)
	}
	opt.CallID = nativeOr(pc.Native, pc.ID)
	revt := events.ToolResult("agent", "ask-ops.probe_host", "ok", opt)
	if revt.Payload["call_id"] != "loopc-aaa" {
		t.Fatalf("tool_result 载荷 call_id 必须是原生唯一 ID，got %v", revt.Payload["call_id"])
	}
	if revt.Payload["display_id"] != "t1" {
		t.Fatalf("tool_result display_id 应为 t1（lastDisplay 只读反查），got %v", revt.Payload["display_id"])
	}

	// 跨环节重号形态（回归主场景）：第二个环节的新 pairer 同样铸 t1——事件键取
	// native 后两环节 call_id 不再相撞。
	p2 := newToolPairer()
	d2 := p2.call("loopc-bbb", "ask-ops.get_logs", "dg2")
	evt2 := events.ToolCall("agent", 1, "ask-ops.get_logs", nativeOr(d2, "loopc-bbb"), "{}")
	if evt2.Payload["call_id"] == evt.Payload["call_id"] {
		t.Fatal("不同环节的原生 ID 不得相同（展示号重号不应泄漏到事件键）")
	}

	// 原生 ID 缺席回落（旧事件/异常流兼容）：call_id 回落展示号，行为同既有。
	if got := nativeOr("", "t9"); got != "t9" {
		t.Fatalf("native 空应回落展示号，got %s", got)
	}
}
