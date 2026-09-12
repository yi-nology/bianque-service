// Package dispatch 实现「权限即拓扑」：agent 间可达性由编译期 allow 矩阵物理决定（PHASE1_PLAN §4.2）。
// 守卫核心已下沉 agentkit/dispatch（v0.9.5，EdgeSource 抽象）；本文件只保留 bianque 侧
// 类型别名与 agents.Registry 适配器——既有调用面（*Guard / *DenyError / NewGuard）零改动。
// 被拒绝的派发返回结构化 *DenyError——调用方不得转述、不得降级，按失败兜底如实上报（kyaiops 铁律）。
package dispatch

import (
	adispatch "git.enjoye.top/enjoydream/agentkit/dispatch"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// DenyError 结构化拒绝（落 bq_event type=dispatch_denied 的载荷来源）。
type DenyError = adispatch.DenyError

// Guard 派发守卫：allow 矩阵来自 registry（启动校验过的拓扑），运行期只读。
type Guard = adispatch.Guard

// registryEdgeSource agents.Registry → agentkit EdgeSource 最小投影。
type registryEdgeSource struct{ reg *agents.Registry }

func (s registryEdgeSource) Slugs() []string { return s.reg.Slugs() }

func (s registryEdgeSource) DispatchAllow(slug string) []string {
	def, _ := s.reg.Get(slug)
	return def.DispatchAllow
}

// NewGuard 从注册表构建守卫。
func NewGuard(reg *agents.Registry, maxDepth int) *Guard {
	return adispatch.NewGuard(registryEdgeSource{reg: reg}, maxDepth)
}
