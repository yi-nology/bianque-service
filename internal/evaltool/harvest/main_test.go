// 收割过滤语义测试（批次一百九十四）：clarify/自主面/调度员重发布默认剔除，
// 标准分诊（含 self）保留；-include-autonomy 放开自主面。
package harvest

import "testing"

func TestFilterPayload(t *testing.T) {
	keep := func(p routedPayload, inc bool) bool {
		k, _ := filterPayload(p, inc)
		return k
	}
	if keep(routedPayload{Target: "workflow/fault-diagnosis", Source: "keyword"}, false) != true {
		t.Fatal("标准分诊应保留")
	}
	if keep(routedPayload{Target: "self", Source: "llm"}, false) != true {
		t.Fatal("self 也是路由结论应保留")
	}
	if keep(routedPayload{Target: "x", Action: "clarify"}, false) {
		t.Fatal("clarify 反问应剔除")
	}
	if keep(routedPayload{Target: "x", Autonomy: "memory_hint"}, false) {
		t.Fatal("自主面调整默认剔除")
	}
	if !keep(routedPayload{Target: "x", Autonomy: "memory_hint"}, true) {
		t.Fatal("include-autonomy 应放开自主面")
	}
	if keep(routedPayload{Target: "x", Source: "supervisor"}, true) {
		t.Fatal("调度员重发布恒剔除")
	}
	if keep(routedPayload{Target: "", Source: "keyword"}, false) {
		t.Fatal("无 target 应剔除")
	}
}
