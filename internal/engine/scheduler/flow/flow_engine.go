package flow

import (
	"context"
	"sync"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/wfengine"
)

// 编排执行子结构（god object 分解 · 第 2 簇：flow 大簇 42 方法 / 65 簇内边）。
//
// 与 publisher（上一簇）的区别，直接来自那轮的实测教训：
//   - publisher 是小簇，保留门面对指标无贡献 → 只求关注点隔离；
//   - flow 是大簇，且实测**方法体内零 Scheduler 字段访问**（只用方法、不碰状态），
//     因此可以**纯接口化**：本结构不持任何状态，只向 Core 索取。
//
// Core 的 17 个方法是 42 个方法簇外依赖的**实测全集**
// （簇内 65 条边，簇外仅此），签名取自抽取前的真实定义，非设计臆测。
// 依赖方向单向（Engine → Core），不成环；方法均为包内小写，
// 实现方只能是本包 Scheduler，外部无法伪造——这保证拆出去的编排面不会被外部乱接。
//
// 同一结构里已天然分两层：**通用环节执行机制**（RunAgentStep / OpenFlowStep /
// FanoutReports / execChainSteps / startChainStep …）与**宿主编排图**
// （faultChain / patrolFlow / healthcheckFlow / runPackChain）。前者是继续下沉
// harness 的目标，后者留在宿主——分层在代码里已经可见。
type Core interface {
	contract.PublisherAware // contract.Deps() + Logf/LogWarn + Publisher()
	// Adjudicator 裁决面（结论合议）。
	Adjudicator() contract.Adjudicator
	// Dispatcher 专家调度面（出域判定 + 粘性锚点）。
	Dispatcher() contract.Dispatcher
	// Planner 治理闭环面（提审 + 受审执行）。
	Planner() contract.Planner
	// Verifier 后验校验面（目标核验续跑）。
	Verifier() contract.Verifier
	// PressureMonitor 压力计面（窗口读数 + 上下文压力事件）。
	PressureMonitor() contract.PressureMonitor
	// SessionStatus 会话当前状态（#28 暂停让行：波次边界读 DB，多副本可续）。
	SessionStatus(ctx context.Context, sessionID string) (string, error)
	// ResumePaused 把仍为 paused 的会话交回 running（#28 收尾保活）：暂停落在最后
	// 一波/最后一节点之后时没有下一次边界检查，不收尾会把会话永久留在 paused。
	ResumePaused(ctx context.Context, sessionID string) bool
}

// Engine 编排执行面：无状态，纯委托（wf* 为迁移 M1 的懒装配缓存）。
type Engine struct {
	c Core

	// wf* runtime Workflow 引擎的进程内 binder 懒装配（迁移 M1，wf_bridge.go）。
	// binder 持有内存快照存储与所有权闸，按 Engine 生命周期复用；单次执行只
	// 新建 Runner（Deps 绑定运行态）。sync.Once 防并发重复装配。
	// ⚠️ 不 import goagent-runtime/runtime 包（sqlite 驱动双注册必炸，批714）。
	wfOnce    sync.Once
	wfBinderV wfengine.Binder
	wfErr     error
}

func New(c Core) *Engine { return &Engine{c: c} }
