package agents

import "testing"

func TestResolveJSONPointer(t *testing.T) {
	doc := map[string]any{
		"severity": "high",
		"recommendation": map[string]any{
			"action": "restart",
			"steps":  []any{"stop", "start"},
		},
		"evidence": []any{
			map[string]any{"tool": "df", "ok": true},
			map[string]any{"tool": "free"},
		},
		"a/b": map[string]any{"~key": 42},
	}
	cases := []struct {
		name    string
		pointer string
		want    any
		ok      bool
	}{
		{name: "空指针取整包", pointer: "", want: doc, ok: true},
		{name: "顶层字段", pointer: "/severity", want: "high", ok: true},
		{name: "嵌套", pointer: "/recommendation/action", want: "restart", ok: true},
		{name: "数组索引", pointer: "/recommendation/steps/1", want: "start", ok: true},
		{name: "数组内对象", pointer: "/evidence/0/tool", want: "df", ok: true},
		{name: "转义 ~1", pointer: "/a~1b/~0key", want: 42, ok: true},
		{name: "缺字段", pointer: "/missing", ok: false},
		{name: "数组越界", pointer: "/evidence/2", ok: false},
		{name: "前导零非法", pointer: "/evidence/00", ok: false},
		{name: "追加位置不可读", pointer: "/evidence/-", ok: false},
		{name: "穿透标量", pointer: "/severity/x", ok: false},
		{name: "缺前导斜杠", pointer: "severity", ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ResolveJSONPointer(doc, tc.pointer)
			if ok != tc.ok {
				t.Fatalf("ok=%v want %v（got=%v）", ok, tc.ok, got)
			}
			if !tc.ok {
				return
			}
			if m, isMap := tc.want.(map[string]any); isMap {
				if gotMap, ok := got.(map[string]any); !ok || len(gotMap) != len(m) {
					t.Fatalf("整包指针结果不符: %#v", got)
				}
				return
			}
			if got != tc.want {
				t.Fatalf("got %#v want %#v", got, tc.want)
			}
		})
	}
}
