package scheduler

import (
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/adjudicate"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/clarify"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/compact"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/experts"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/finalize"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/flow"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/generalist"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/pressure"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/publish"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/queue"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/recovery"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/target"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/verify"
	"sync"
	"sync/atomic"
	"time"
)

// 调度器核心：类型装配、事件出口、会话主循环 HandleTask。
// 按职责拆分：dialogue.go 跨轮历史 · usage.go 用量计价 · steps.go 环节执行
// flows.go 编排流 · plan.go 治理闭环 · recovery.go 中断恢复与取消。

// Logger 调度器最小日志面（logx.Logger 的子集；nil = 静默）。
type Scheduler struct {
	deps atomic.Pointer[Deps] // 平台化热替换：reload/启停后整体原子换新（Swap）

	bootedAt time.Time // 进程启动锚点（RecoverBootOrphans 判据零点；New 时定格，由 recovery 快照）

	// 子结构惰性初始化（sync.Once）：本仓约定 Scheduler 零值可用——25 处测试直构
	// &Scheduler{} 绕过 New（见 publisher.gate「tests 直构时 Deps 未装配」注释）。
	// 故子结构一律惰性建，New 与零值构造两条路径行为一致。
	flOnce sync.Once // flowEngine 惰性建
	fl     *flow.Engine
	pbOnce sync.Once // publisher 惰性建
	pb     *publish.Publisher
	tgOnce sync.Once // targetResolver 惰性建
	tg     *target.TargetResolver
	rcOnce sync.Once // recovery 惰性建（持取消注册表 + 启动锚点）
	rc     *recovery.Recovery
	pmOnce sync.Once // pressureMonitor 惰性建
	pm     *pressure.PressureMonitor
	gsOnce sync.Once // contract.Generalist 惰性建
	gs     *generalist.Generalist
	fnOnce sync.Once // finalizer 惰性建
	fn     *finalize.Finalizer
	clOnce sync.Once // contract.Clarifier 惰性建
	cl     *clarify.Clarifier
	vfOnce sync.Once // verifier 惰性建
	vf     *verify.Verifier
	cxOnce sync.Once // contract.Compactor 惰性建
	cx     *compact.Compactor
	plOnce sync.Once // contract.Planner 惰性建
	pl     contract.Planner
	ajOnce sync.Once // adjudicator 惰性建
	aj     *adjudicate.Adjudicator
	dpOnce sync.Once // contract.Dispatcher 惰性建（持能力画像缓存）
	dp     *experts.Dispatcher
	qOnce  sync.Once // inputQueue 惰性建
	q      *queue.InputQueue
	tbOnce sync.Once // 单轮 token 预算计数（turn_budget.go）惰性建
	tb     *turnBudget

	eventsDropped atomic.Int64 // 事件落库失败累计（审计+SSE 双丢，非零即 DB 面异常；指标面直读）
}

// New 构造。
func New(deps Deps) *Scheduler {
	s := &Scheduler{bootedAt: time.Now()}
	s.deps.Store(&deps)
	return s
}

// d 当前生效依赖集（读无锁；运行中会话持旧值跑完，新意图用新值）。
// 未装配（tests 直构 &Scheduler{}）时返回空集——各字段零值语义与旧 deps 零值一致。
func (s *Scheduler) d() *Deps {
	if dp := s.deps.Load(); dp != nil {
		return dp
	}
	return &Deps{}
}

// Swap 原子换依赖集（启动装配/测试夹具用）；须传入完整 Deps。
//
// ⚠️ 本方法写的是「基于自己读到的快照」，与并发的配置热更之间是 last-write-wins：
// 先 Deps() 再改字段再 Swap，会把期间落库的治理开关静默回滚（TestSetConfigDoesNotLoseReloadDeps
// 实弹抓过）。**热替换（reload）必须走 ReloadDeps**——它在最新快照上重放变更，
// CAS 重试保证「reload 换执行侧」与「settings 改治理开关」互不覆盖。
func (s *Scheduler) Swap(nd Deps) { s.deps.Store(&nd) }

// ReloadDeps 依赖热替换的唯一写入口（ExpertSvc reload 的 rebuild 钩子）：mutate 在
// **最新快照**的副本上重放，CAS 失败即重新读取再重放——与 setConfig 同一重试内核。
// mutate 可能被执行多次（CAS 争用），必须只改字段、不产生外部副作用。
func (s *Scheduler) ReloadDeps(mutate func(*Deps)) { s.setConfig(mutate) }

// setConfig 配置面热更的**唯一写入口**：CAS 重试直到换入成功。
//
// 为什么不用「读快照→改字段→整体 Store」（旧写法）：
//
//	旧：nd := *s.d(); nd.X = v; s.deps.Store(&nd)      ← 读-改-写，会丢并发更新
//
// 故障形态（实弹推导，非理论）：reload 与 settings 保存并发时——
//  1. reload  读快照 S0 → 改 Reg/Guard/Runner/Pool/Chains → 换入 S1
//  2. settings 读快照 **S0**（在 1 之前读的）→ 改治理开关 → 换入 S2
//  3. 结果：S2 里带着**旧的 Reg/Runner/Pool**，reload 的热替换被静默回滚，
//     而 reload 日志照样打「热替换成功」——专家注册表与 Runner 不一致，
//     且没有任何报错。
//
// CAS 重试把「丢更新」变成「重试到成功」：失败说明期间有人换过，重新读新快照重做。
// 争用面极小（配置保存 + reload 都是低频路径），重试成本可忽略。
func (s *Scheduler) setConfig(mutate func(*Deps)) {
	for {
		old := s.deps.Load()
		base := &Deps{}
		if old != nil {
			base = old
		}
		nd := *base
		mutate(&nd)
		if s.deps.CompareAndSwap(old, &nd) {
			return
		}
	}
}

// SetGovernance 运行时治理开关（settings 页热更新，spec 2026-09-20-console-settings-page）：
// 经 setConfig 换入，下一个编排即生效；与 reload 并发**不再丢更新**（CAS 重试）。
func (s *Scheduler) SetGovernance(chainAllowExecute, judgeEnabled bool) {
	s.setConfig(func(d *Deps) {
		d.ChainAllowExecute = chainAllowExecute
		d.JudgeEnabled = judgeEnabled
	})
}

// SetIntentModel 热更意图模型名（llm_usage 归因展示/定价键；settings 页模型换装跟随）。
func (s *Scheduler) SetIntentModel(name string) {
	s.setConfig(func(d *Deps) { d.IntentModel = name })
}

// SetPricing 热更定价表（settings 页覆盖层；usage 计价逐次读 d()，下一笔 llm_usage 即生效）。
func (s *Scheduler) SetPricing(pricing map[string]ModelPricing) {
	s.setConfig(func(d *Deps) { d.Pricing = pricing })
}

// SetTimeouts 热更编排运行时上限（settings 页治理覆盖；SessionTimeout 逐次读 d()、
// StepTimeout 环节启动时读——保存后新会话/新环节即生效，进行中不回溯）。
func (s *Scheduler) SetTimeouts(session, step time.Duration) {
	s.setConfig(func(d *Deps) {
		d.SessionTimeout = session
		d.StepTimeout = step
	})
}

// Deps 当前依赖集快照拷贝（rebuild 派生新 Deps 的基准）。
func (s *Scheduler) Deps() Deps { return *s.d() }

func (s *Scheduler) logf(format string, args ...any) {
	if s.d().Log != nil {
		s.d().Log.Errorf(format, args...)
	}
}

// logWarn 告警档日志（logf 恒为 error 档；降级/回落这类「已自愈但需留痕」的场景走这里）。
func (s *Scheduler) logWarn(format string, args ...any) {
	if s.d().Log != nil {
		s.d().Log.Warnf(format, args...)
	}
}
