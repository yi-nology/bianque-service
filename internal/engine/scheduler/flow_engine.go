package scheduler

import (
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/pressure"
	"time"
)

// 编排执行子结构（god object 分解 · 第 2 簇：flow 大簇 42 方法 / 65 簇内边）。
//
// 与 publisher（上一簇）的区别，直接来自那轮的实测教训：
//   - publisher 是小簇，保留门面对指标无贡献 → 只求关注点隔离；
//   - flow 是大簇，且实测**方法体内零 Scheduler 字段访问**（只用方法、不碰状态），
//     因此可以**纯接口化**：本结构不持任何状态，只向 flowCore 索取。
//
// flowCore 的 17 个方法是 42 个方法簇外依赖的**实测全集**
// （簇内 65 条边，簇外仅此），签名取自抽取前的真实定义，非设计臆测。
// 依赖方向单向（flowEngine → flowCore），不成环；方法均为包内小写，
// 实现方只能是本包 Scheduler，外部无法伪造——这保证拆出去的编排面不会被外部乱接。
//
// 同一结构里已天然分两层：**通用环节执行机制**（RunAgentStep / OpenFlowStep /
// FanoutReports / execChainSteps / startChainStep …）与**宿主编排图**
// （faultChain / patrolFlow / healthcheckFlow / runPackChain）。前者是继续下沉
// harness 的目标，后者留在宿主——分层在代码里已经可见。
type flowCore interface {
	Adjudicator() contract.Adjudicator
	d() *Deps
	Dispatcher() contract.Dispatcher
	execTimeout() time.Duration
	logWarn(format string, args ...any)
	logf(format string, args ...any)
	Planner() contract.Planner
	pressure() *pressure.PressureMonitor
	Publisher() contract.Publisher
	Verifier() contract.Verifier
}

// flowEngine 编排执行面：无状态，纯委托。
type flowEngine struct{ c flowCore }

func newFlowEngine(c flowCore) *flowEngine { return &flowEngine{c: c} }

// flow 惰性访问器：零值 Scheduler 也可用（sync.Once 零值即就绪）。
func (s *Scheduler) flow() *flowEngine {
	s.flOnce.Do(func() { s.fl = newFlowEngine(s) })
	return s.fl
}
