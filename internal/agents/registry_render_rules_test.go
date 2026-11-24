package agents

import "testing"

// RenderRulesFor 两形态归一：包声明裸名索引 vs runner 装饰链命名空间暴露名。
// 精确命中优先；miss 且带 `.` 取尾段后缀再查（kylin-insight.insights_query_metrics
// → insights_query_metrics）。 regression：kylin-insight 0.5.1 轮 charts=0 病根。
func TestRenderRulesForSuffixMatch(t *testing.T) {
	reg := &Registry{renderRules: map[string][]PackRenderRule{
		"insights_query_metrics": {{ID: "ai-query-metrics", Tool: "insights_query_metrics"}},
		"ask_ops.get_logs":       {{ID: "gw-x", Tool: "ask_ops.get_logs"}},
	}}
	cases := []struct {
		tool string
		want string // 期望命中规则的 ID（空=nil）
	}{
		{tool: "insights_query_metrics", want: "ai-query-metrics"},               // 精确优先
		{tool: "kylin-insight.insights_query_metrics", want: "ai-query-metrics"}, // 命名空间→尾段
		{tool: "kylin-insight.todo_plan", want: ""},                              // 命名空间但无规则
		{tool: "todo_plan", want: ""},                                            // 无规则
		{tool: "", want: ""},                                                     // 空名安全
	}
	for _, tc := range cases {
		got := reg.RenderRulesFor(tc.tool)
		if tc.want == "" {
			if got != nil {
				t.Fatalf("%q: want nil, got %v", tc.tool, got)
			}
			continue
		}
		if len(got) != 1 || got[0].ID != tc.want {
			t.Fatalf("%q: want rule %q, got %v", tc.tool, tc.want, got)
		}
	}
	// 未登记命名空间前缀不误命中
	if got := reg.RenderRulesFor("ns.pack.unknown"); got != nil {
		t.Fatalf("unknown suffix must miss, got %v", got)
	}
}
