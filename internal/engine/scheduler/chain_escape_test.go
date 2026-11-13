package scheduler

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/intent"
)

// 链会话追问出域判定（方案 B）：概念题/显式路由词逃逸，链相关追问保持链直派。
func TestChainPinnedEscape(t *testing.T) {
	cases := []struct {
		in        string
		routeWord bool
		want      bool
	}{
		{"什么是 load average", false, true}, // 概念题逃逸
		{"cpu limit 是什么意思", false, true},  // 构式后缀概念题逃逸
		{"介绍一下服务网格 istio", false, true},   // 构式前缀概念题逃逸
		{"继续检查内存泄漏", false, false},        // 链相关追问=回链
		{"web-01 磁盘占用还是很高", false, false}, // 链相关追问=回链
		{"让安全检测专家看一下", true, true},        // 显式路由词逃逸
	}
	for _, c := range cases {
		if got := intent.ChainPinnedEscape(c.in, c.routeWord); got != c.want {
			t.Fatalf("intent.ChainPinnedEscape(%q, routeWord=%v) = %v, want %v", c.in, c.routeWord, got, c.want)
		}
	}
}
