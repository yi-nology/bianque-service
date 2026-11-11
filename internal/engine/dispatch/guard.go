// Package dispatch 是 agent-harness 派发守卫的**扁鹊侧适配层**。
//
// 守卫机制（allow 矩阵物化 + 深度上限 + 自派发拒绝 + 环检测）已下沉 harness
// [github.com/yi-nology/goagent-kernel/dispatch]；本包只做一件事——把扁鹊的
// 专家注册表投影成 harness 的 EdgeSource 抽象，并保持既有调用面签名不变
// （run.go 与各测试共 8 处 NewGuard(reg, maxDepth) 零改动）。
//
// 拓扑数据属于扁鹊资产：allow 矩阵来自 internal/agents 注册表（领域包 experts/ 外置），
// harness 侧不认识任何具体 agent。「全拓扑只有一条边能到达执行器」是扁鹊的产品级安全
// 不变量，其断言测试（guard_test.go）刻意留在本仓而非 harness。
package dispatch

import (
	hdispatch "github.com/yi-nology/goagent-kernel/dispatch"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// DenyError 结构化拒绝（落 bq_event type=dispatch_denied 的载荷来源）。
type DenyError = hdispatch.DenyError

// Guard 派发守卫：allow 矩阵来自注册表（启动校验过的拓扑），运行期只读。
type Guard = hdispatch.Guard

// registryEdgeSource agents.Registry → harness EdgeSource 最小投影。
type registryEdgeSource struct{ reg *agents.Registry }

func (s registryEdgeSource) Slugs() []string { return s.reg.Slugs() }

func (s registryEdgeSource) DispatchAllow(slug string) []string {
	def, _ := s.reg.Get(slug)
	return def.DispatchAllow
}

// NewGuard 从注册表构建守卫。
func NewGuard(reg *agents.Registry, maxDepth int) *Guard {
	return hdispatch.NewGuard(registryEdgeSource{reg: reg}, maxDepth)
}
