package bianque

// #29 成本口径单源（列表/详情/运行面共用）：unknown/partial/estimated/空四态。

import "testing"

func TestCostStatusOf(t *testing.T) {
	cases := []struct {
		calls, unpriced int64
		cost            float64
		want            string
	}{
		{0, 0, 0, ""},
		{2, 2, 0, "unknown"},
		{3, 1, 0.02, "partial"},
		{3, 1, 0, "unknown"},
		{2, 0, 0.5, "estimated"},
		{2, 0, 0, "estimated"}, // 显式 0 单价免费模型
	}
	for _, c := range cases {
		if got := costStatusOf(c.calls, c.unpriced, c.cost); got != c.want {
			t.Fatalf("costStatusOf(%d,%d,%v)=%q want %q", c.calls, c.unpriced, c.cost, got, c.want)
		}
	}
}
