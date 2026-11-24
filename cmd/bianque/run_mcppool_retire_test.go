package main

// 退役池收口用例（批次五百零四，mcpkit v0.12.0 Pool.Drain 接线）。
//
// 判定面：热换面换下的旧池必须**确定性收口**（宽限期后 Drain），而不是「漏着等闲置
// 回收」——回收时机取决于对端空闲行为，不受本方控制。用例打在决策点上：
// 「到点是否 Drain 并摘除登记」与「停机是否收口残余退役池」。
//
// 可观测口径：Drain 后池置 closed ⇒ Pool.Tools 必报「池已关闭」（mcpkit 不从缓存
// 复活连接）。故无需真起 MCP server：URL 指向必然不可达的本地端口，正常路径若未
// 关闭会尝试拨号（慢/送 ECONNREFUSED），关闭路径立即返回——两种结果文本不同，可判。

import (
	"context"
	"strings"
	"testing"
	"time"

	agentkitmcp "github.com/oagentkit/mcpkit/mcp"
)

// deadPool 不可达 server 的池（只用其 closed 语义）。
func deadPool() *agentkitmcp.Pool {
	return agentkitmcp.NewPool(agentkitmcp.ServerConfig{Name: "srv", URL: "http://127.0.0.1:1/mcp"})
}

// poolClosed 探测池是否已收口：closed 池的 Tools 必带「池已关闭」。
func poolClosed(p *agentkitmcp.Pool) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	res, err := p.Tools(ctx, []agentkitmcp.ToolSpec{{Server: "srv"}})
	if err != nil {
		return strings.Contains(err.Error(), "池已关闭")
	}
	if ferr := res.Failed["srv"]; ferr != nil {
		return strings.Contains(ferr.Error(), "池已关闭")
	}
	return false
}

func retiredLen(m *mcpRuntime) int {
	m.retired.mu.Lock()
	defer m.retired.mu.Unlock()
	return len(m.retired.list)
}

// TestRetireGraceThenDrain 宽限期到点：Drain 收口 + 登记摘除。
func TestRetireGraceThenDrain(t *testing.T) {
	var m mcpRuntime
	p := deadPool()
	m.retireAfter(20*time.Millisecond, p)
	if got := retiredLen(&m); got != 1 {
		t.Fatalf("退役池应登记：想 1 得 %d", got)
	}
	deadline := time.Now().Add(5 * time.Second)
	for retiredLen(&m) > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("宽限期到点应摘除登记（仍 %d 条）", retiredLen(&m))
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !poolClosed(p) {
		t.Fatal("宽限期到点应 Drain 收口（池未关闭）")
	}
}

// TestDrainRetiredAtShutdown 停机收口：宽限期未到的退役池也一并收口并清表。
func TestDrainRetiredAtShutdown(t *testing.T) {
	var m mcpRuntime
	a, b := deadPool(), deadPool()
	m.retireAfter(time.Hour, a) // 宽限期远未到（模拟停机早于宽限）
	m.retireAfter(time.Hour, b)
	if got := retiredLen(&m); got != 2 {
		t.Fatalf("退役池应登记 2 条：得 %d", got)
	}
	m.drainRetired(0) // 停机路径：不等待（turn-drain 已先行）
	if got := retiredLen(&m); got != 0 {
		t.Fatalf("停机应收口清表：剩 %d 条", got)
	}
	if !poolClosed(a) || !poolClosed(b) {
		t.Fatal("停机应 Drain 全部退役池")
	}
	// 幂等：重复调用无副作用（也不得 panic）
	m.drainRetired(0)
	if got := retiredLen(&m); got != 0 {
		t.Fatalf("重复收口应保持空表：得 %d", got)
	}
}

// TestRetireNilNoop 无旧池（首次装配）不登记。
func TestRetireNilNoop(t *testing.T) {
	var m mcpRuntime
	m.retire(nil)
	m.retireAfter(time.Millisecond, nil)
	if got := retiredLen(&m); got != 0 {
		t.Fatalf("nil 旧池不应登记：得 %d", got)
	}
}
