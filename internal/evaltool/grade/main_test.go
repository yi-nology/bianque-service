package grade

// 报告结构断言单测（批次二百九十六，差距审计 P1-6）：gradeStructure 五态——
// 合规/旧会话 n/a/解析失败/关键字段空/高置信无证据。

import "testing"

func TestGradeStructure(t *testing.T) {
	// 合规（高置信带证据）。
	ok, why := gradeStructure(`{"agent_name":"a","conclusion":"c","summary":"s","confidence":"high","evidence":[{"tool":"t"}]}`)
	if !ok || why != "" {
		t.Fatalf("合规应通过: ok=%v why=%s", ok, why)
	}
	// 合规（中置信无证据合法）。
	ok, _ = gradeStructure(`{"agent_name":"a","conclusion":"c","summary":"s","confidence":"medium"}`)
	if !ok {
		t.Fatal("中置信无证据应通过")
	}
	// 旧会话无机器面：n/a（调用方单列不计分）。
	ok, why = gradeStructure("")
	if ok || why != "n/a" {
		t.Fatalf("空存档应 n/a: ok=%v why=%s", ok, why)
	}
	// 解析失败。
	ok, why = gradeStructure(`not-json`)
	if ok || why != "JSON 解析失败" {
		t.Fatalf("坏 JSON 应报解析失败: ok=%v why=%s", ok, why)
	}
	// 关键字段空。
	for _, raw := range []string{
		`{"agent_name":"","conclusion":"c","summary":"s"}`,
		`{"agent_name":"a","conclusion":"","summary":"s"}`,
		`{"agent_name":"a","conclusion":"c","summary":"  "}`,
	} {
		// 循环体内只用 ok，不用 why——why 在循环外还要继续用（下方两处断言），
		// 故这里另起变量，不复用外层的 why（复用会让 ineffassign 报「赋值后未用」，
		// 而直接把外层 why 改成 _ 又会破坏循环外的断言）。
		if ok, _ = gradeStructure(raw); ok {
			t.Fatalf("关键字段空应不通过: %s", raw)
		}
	}
	// 高置信无证据（报告面最常见的虚构形态）。
	ok, why = gradeStructure(`{"agent_name":"a","conclusion":"c","summary":"s","confidence":"high"}`)
	if ok || why != "high 置信无 evidence" {
		t.Fatalf("高置信无证据应不通过: ok=%v why=%s", ok, why)
	}
}
