// Package dispatch 实现「权限即拓扑」：agent 间可达性由编译期 allow 矩阵物理决定（PHASE1_PLAN §4.2）。
// 被拒绝的派发返回结构化 *DenyError——调用方不得转述、不得降级，按失败兜底如实上报（kyaiops 铁律）。
package dispatch

import (
	"fmt"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// DenyError 结构化拒绝（落 bq_event type=dispatch_denied 的载荷来源）。
type DenyError struct {
	Caller string
	Callee string
	Depth  int
	Reason string // not_allowed | depth_exceeded | self_dispatch
}

func (e *DenyError) Error() string {
	return fmt.Sprintf("派发被拒绝: %s → %s (depth=%d, reason=%s)", e.Caller, e.Callee, e.Depth, e.Reason)
}

// Guard 派发守卫：allow 矩阵来自 registry（启动校验过的拓扑），运行期只读。
type Guard struct {
	allow    map[string]map[string]struct{}
	maxDepth int
}

// NewGuard 从注册表构建守卫。
func NewGuard(reg *agents.Registry, maxDepth int) *Guard {
	g := &Guard{allow: make(map[string]map[string]struct{}), maxDepth: maxDepth}
	for _, slug := range reg.Slugs() {
		def, _ := reg.Get(slug)
		edges := make(map[string]struct{}, len(def.DispatchAllow))
		for _, target := range def.DispatchAllow {
			edges[target] = struct{}{}
		}
		g.allow[slug] = edges
	}
	return g
}

// Assert 校验 caller→callee 派发；不合法返回 *DenyError。
func (g *Guard) Assert(caller, callee string, depth int) error {
	if caller == callee {
		return &DenyError{Caller: caller, Callee: callee, Depth: depth, Reason: "self_dispatch"}
	}
	if depth >= g.maxDepth {
		return &DenyError{Caller: caller, Callee: callee, Depth: depth, Reason: "depth_exceeded"}
	}
	if _, ok := g.allow[caller][callee]; !ok {
		return &DenyError{Caller: caller, Callee: callee, Depth: depth, Reason: "not_allowed"}
	}
	return nil
}

// AssertDepth 仅校验深度（引擎内部环节推进用）。
func (g *Guard) AssertDepth(depth int) error {
	if depth >= g.maxDepth {
		return &DenyError{Caller: "", Callee: "", Depth: depth, Reason: "depth_exceeded"}
	}
	return nil
}

// Allowed 只读查询（供事件载荷/诊断页面展示可达性）。
func (g *Guard) Allowed(caller, callee string) bool {
	_, ok := g.allow[caller][callee]
	return ok
}
