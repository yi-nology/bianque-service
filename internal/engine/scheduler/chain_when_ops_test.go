package scheduler

// chainWhenOps 条件判定算子注册表锁（2026-10-04 注册表化配套）：算子语义单源
// chain_eval.go，此处锁定 eq/ne/in 契约与未登记算子的 deny-by-default。

import "testing"

func TestChainCmp(t *testing.T) {
	cases := []struct {
		op   string
		got  string
		want any
		ok   bool
	}{
		{"eq", "high", "high", true},
		{"eq", "HIGH", "high", false}, // 契约：got 由调用方归一（evalChainWhen 已 ToLower），算子只归一 want 侧
		{"eq", "high", "HIGH", true},
		{"eq", "medium", "high", false},
		{"ne", "medium", "high", true},
		{"ne", "high", "high", false},
		{"in", "high", []string{"high", "medium"}, true},
		{"in", "low", []string{"high", "medium"}, false},
		{"in", "high", []any{"high", "medium"}, true}, // YAML 列表解码为 []any 形态
		{"in", "high", "high", true},                  // want 单字符串=单元素列表（chainStringList string 分支）
		{"gt", "high", "low", false},                  // 未登记算子 deny by default
		{"", "high", "high", false},
	}
	for _, c := range cases {
		if got := chainCmp(c.op, c.got, c.want); got != c.ok {
			t.Errorf("chainCmp(%q, %q, %v) = %v, want %v", c.op, c.got, c.want, got, c.ok)
		}
	}
	// 词表锁定：新增算子在此登记（与前端 whenValueEditor 的 op 下拉同源语义）。
	for _, op := range []string{"eq", "ne", "in"} {
		if _, ok := chainWhenOps[op]; !ok {
			t.Errorf("算子 %q 注册表缺席", op)
		}
	}
}
