package main

// 意图路由目标的**有界词表**判据（批次五百八十三）。
//
// 指标 label 的值域是封闭的（kernel metrics 的禁区清单禁的是键，值域收敛是埋点侧
// 的责任）：intentTargetKind 必须只吐 self|agent|none——把专家 slug 直接当 label
// 就是无界基数（目录增长 ⇒ 时序数膨胀）。本用例钉住这三值，防将来有人「顺手」把
// 原始 target 传回去。

import "testing"

func TestIntentTargetKind(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", "none"},              // payload 缺 target（存量/异常事件）
		{"self", "self"},          // contract.TargetSelf：调度自答
		{"oo-devops", "agent"},    // 任一专家 slug 都归并为同一档
		{"argus-review", "agent"}, // 同上（不因 slug 不同产生新时序）
	}
	for _, tc := range cases {
		if got := intentTargetKind(tc.in); got != tc.want {
			t.Fatalf("intentTargetKind(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
