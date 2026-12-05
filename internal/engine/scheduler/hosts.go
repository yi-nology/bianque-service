package scheduler

// 宿主适配层：把 Scheduler 的能力面适配成各簇的 Core 契约，并持有各簇的惰性访问器。
//
// 本文件是「拆包后宿主与簇之间**唯一**的接线面」——各簇的接入点都在这里，
// 便于一眼看全「宿主给了谁什么」：
//
//   - 上半部 `host` 适配器：把宿主的私有/公开能力**适配成契约**（委托给簇的访问器）；
//   - 下半部各簇的惰性访问器：零值 Scheduler 也可用（sync.Once 零值即就绪）。
//
// ## 为什么用适配器而不是让 Scheduler 直接实现契约
//
// Scheduler 已有的公开方法名（Deps() Deps 返回值拷贝）与契约面（Base.Deps() *Deps
// 返回指针）**同名不同签名**，直接实现就得改公开 API（外部 25 处引用）。适配器把两套
// 命名空间隔开——宿主私有面留在 Scheduler，簇只认契约。
//
// 这也是 agent-harness/contract 的做法：契约由「最小宿主」实现（见其
// contract_test.go 的 fakeRun/fakeSink），不要求生产宿主满足某个具体方法集。

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/oagentkit/rag"
	"github.com/oagentkit/toolgate/policy"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/adjudicate"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/clarify"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/compact"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/experts"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/finalize"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/flow"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/generalist"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/plan"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/pressure"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/publish"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/queue"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/recovery"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/target"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/verify"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// ── host 适配器：簇 → 宿主 ────────────────────────────────────────────

// host 簇 → 宿主的适配器（一个实例满足所有簇的 Core 契约：接口是结构化的，
// 实现方的方法集是超集即可）。
type host struct{ s *Scheduler }

// Deps 当前生效依赖集（指针语义）。
func (h host) Deps() *Deps { return h.s.d() }

// Logf 错误档日志。
func (h host) Logf(format string, args ...any) { h.s.logf(format, args...) }

// LogWarn 告警档日志。
func (h host) LogWarn(format string, args ...any) { h.s.logWarn(format, args...) }

// Dropped 丢事件计数自增（原子加一后返回新值）。
func (h host) Dropped() int64 { return h.s.dropped() }

// Publisher 事件发布面（供各簇 Core 契约索取）。
func (h host) Publisher() contract.Publisher { return h.s.Publisher() }

// Flow 编排引擎面（窄接口破环的宿主端点）。
func (h host) Flow() contract.Flow { return h.s.Flow() }

// Verifier 后验校验面（供治理闭环簇 Core 契约索取）。
func (h host) Verifier() contract.Verifier { return h.s.Verifier() }

// Dispatcher 专家调度面（出域判定 + 粘性锚点）。
func (h host) Dispatcher() contract.Dispatcher { return h.s.Dispatcher() }

// Planner 治理闭环面（提审 + 受审执行）。
func (h host) Planner() contract.Planner { return h.s.Planner() }

// Adjudicator 裁决面（结论合议）。
func (h host) Adjudicator() contract.Adjudicator { return h.s.Adjudicator() }

// Clarifier 澄清面（督导续跑决策）。
func (h host) Clarifier() contract.Clarifier { return h.s.Clarifier() }

// Compactor 上下文打包面（折叠旧结论 + 报告增量流）。
func (h host) Compactor() contract.Compactor { return h.s.Compactor() }

// Finalizer 收尾面（中断路径落终态）。
func (h host) Finalizer() contract.Finalizer { return h.s.finalize() }

// Generalist 通用顾问面（评估口径注记）。
func (h host) Generalist() contract.Generalist { return h.s.Generalist() }

// Queue 输入队列面（中断说明 + 排队清算）。
func (h host) Queue() contract.Queue { return h.s.queue() }

// TargetResolver 目标面（目标反问发起/迁移/消解）。
func (h host) TargetResolver() contract.TargetResolver { return h.s.targetResolver() }

// PressureMonitor 压力计面（窗口读数 + 上下文压力事件）。
func (h host) PressureMonitor() contract.PressureMonitor { return h.s.pressure() }

// SessionStatus 会话当前状态（#28 暂停让行：波次边界读 DB，多副本可续）。
// DB 读失败原样上抛，flow 侧按「观测面抖动不阻塞编排」降级（下一波再判）。
func (h host) SessionStatus(ctx context.Context, sessionID string) (string, error) {
	sess, err := repo.GetSession(ctx, h.s.d().DB, sessionID)
	if err != nil {
		return "", err
	}
	return sess.Status, nil
}

// ResumePaused 收尾保活（#28）：条件迁移 paused→running，零行=已被他路处理。
func (h host) ResumePaused(ctx context.Context, sessionID string) bool {
	ok, err := repo.UpdateSessionStatus(ctx, h.s.d().DB, sessionID, model.SessionPaused, model.SessionRunning)
	return err == nil && ok
}

// PressureHot 压力高水位闸（usage 锚定：预折叠触发条件之一）。
func (h host) PressureHot(ctx context.Context, db *gorm.DB, sessionID string) bool {
	return h.s.pressure().PressureHot(ctx, db, sessionID)
}

// BootedAt 进程启动锚点（恢复面索取：RecoverBootOrphans 判据零点）。
func (h host) BootedAt() time.Time { return h.s.bootedAt }

// CancelCause 取消会话并附带原因（队列簇与恢复簇共用）。
func (h host) CancelCause(sessionID string, cause error) bool {
	return h.s.CancelCause(sessionID, cause)
}

// ── 各簇的宿主接线（惰性访问器 + 宿主对外 API）────────────────────────

// 裁决簇（adjudicate 子包）：门面只给**窄接口**（contract.Adjudicator）——编排面
// 看不到裁决簇的具体类型，裁决面也看不到编排面的具体类型（只经 contract.Flow）。
// 这是簇级解耦的兑现处。
func (s *Scheduler) Adjudicator() contract.Adjudicator {
	s.ajOnce.Do(func() { s.aj = adjudicate.New(host{s}) })
	return s.aj
}

// ModelProfileKnown 模型档案是否在路由器快照内（对外只读查询）。
func (s *Scheduler) ModelProfileKnown(name string) bool {
	return s.Adjudicator().ModelProfileKnown(name)
}

// ApplySemanticFace 语义面装配（对外 API：意图语义层按需热装）。
func (s *Scheduler) ApplySemanticFace(embedder rag.Embedder, minScore float64, queryInstr string) error {
	return s.Adjudicator().ApplySemanticFace(embedder, minScore, queryInstr)
}

// 澄清簇（clarify 子包）：门面只给**窄接口**（contract.Clarifier）——编排面
// （路由决策段 + 模式短路 + 督导续跑）看不到澄清簇的具体类型，澄清簇也看不到编排面
// 的具体类型（只经 contract.Dispatcher / contract.Generalist / contract.Publisher）。
func (s *Scheduler) Clarifier() contract.Clarifier {
	s.clOnce.Do(func() { s.cl = clarify.New(host{s}) })
	return s.cl
}

// 上下文打包簇（compact 子包）：门面只给**窄接口**（contract.Compactor）——编排面
// （历史装配 / 覆写前折叠 / 报告增量流）与用量面（计价）都经它取，看不到本簇的具体类型。
//
// 「用户输入事件出口」（PublishUserInput 等三个方法）留在宿主根包：它们是**宿主对外
// API**（service 层直接调用），不是上下文打包这件事的一部分。
func (s *Scheduler) Compactor() contract.Compactor {
	s.cxOnce.Do(func() { s.cx = compact.New(host{s}) })
	return s.cx
}

// CompactNow 手动强制压缩一轮（页面「立即压缩」，对标 ZCode /compact 命令）。
//
// 与自动折叠的差别：用户显式动作，无视压力阈值，失败响亮返回（不静默降级不熔断计数）；
// 且无视 CompactThresholdTokens 配置（负=只关自动压力折叠，不剥夺显式操作）。
// running/waiting_approval 拒绝——与编排并发会竞写压缩面。
//
// 返回 (compacted, summary, pendingCount, error)；compacted=false=无待折叠材料。
func (s *Scheduler) CompactNow(ctx context.Context, db *gorm.DB, sessionID string) (bool, string, int, error) {
	return s.Compactor().CompactNow(ctx, db, sessionID)
}

// 专家调度簇（experts 子包）：返回**契约接口**（contract.Dispatcher）而非具体类型——
// 跨簇只认契约，具体实现（experts.Dispatcher）不外泄，换实现不动调用面。
func (s *Scheduler) Dispatcher() contract.Dispatcher {
	s.dpOnce.Do(func() { s.dp = experts.New(host{s}) })
	return s.dp
}

// IsChainInView 链视图成员判定（IntentRouter 出域层探针）。
func (s *Scheduler) IsChainInView(slug string) bool { return s.Dispatcher().IsChainInView(slug) }

// 收尾簇（finalize 子包）：门面只给**窄接口**（contract.Finalizer）——编排面
// （成功/失败/超时收尾）与恢复面（中断路径落终态）都经它取，看不到本簇的具体类型。
func (s *Scheduler) finalize() *finalize.Finalizer {
	s.fnOnce.Do(func() { s.fn = finalize.New(host{s}) })
	return s.fn
}

// 编排簇（flow 子包）：门面只给**窄接口**（contract.Flow）——其余簇（治理闭环、裁决、
// 通用顾问、上下文打包、后验校验）都经它取，看不到本簇的具体类型。
func (s *Scheduler) flow() *flow.Engine {
	s.flOnce.Do(func() { s.fl = flow.New(host{s}) })
	return s.fl
}

// Flow 编排引擎面（供各簇 Core 契约索取）——窄接口破环的宿主端点。
func (s *Scheduler) Flow() contract.Flow { return s.flow() }

// 通用顾问簇（generalist 子包）：门面只给**窄接口**（contract.Generalist）——编排面
// 看不到顾问簇的具体类型，顾问面也看不到编排面的具体类型（只经 contract.Flow /
// contract.Dispatcher / contract.Planner）。顾问面的跨簇消费者有两处：编排面
// （通用轨入口）与澄清面（评估模式口径注记）——两处都只认契约，换实现不动调用面。
func (s *Scheduler) Generalist() contract.Generalist {
	return s.generalistImpl()
}

// generalistImpl 通用顾问簇的**具体实现**取用口。
//
// 为什么生产调用面只给窄接口（contract.Generalist）而这里给具体类型：跨簇只认契约，
// 具体类型不外泄——但簇内私有方法（如切档面 SwitchPlanToConfirm）没有跨簇调用者，
// 按纪律不进窄接口，故给宿主留一个取具体实现的入口（仓内测试钉簇内私有面时用）。
func (s *Scheduler) generalistImpl() *generalist.Generalist {
	s.gsOnce.Do(func() { s.gs = generalist.New(host{s}) })
	return s.gs
}

// 治理闭环簇（plan 子包）：门面只给**窄接口**（contract.Planner）——编排面看不到治理簇
// 的具体类型，治理面也看不到编排面的具体类型（只经 contract.Flow / contract.Verifier）。
func (s *Scheduler) Planner() contract.Planner {
	s.plOnce.Do(func() { s.pl = plan.New(host{s}) })
	return s.pl
}

// 压力簇（pressure 子包）。
func (s *Scheduler) pressure() *pressure.PressureMonitor {
	s.pmOnce.Do(func() { s.pm = pressure.New(host{s}) })
	return s.pm
}

// 事件发布簇（publish 子包）：返回**契约接口**（contract.Publisher）而非具体类型——
// 跨簇只认契约，具体实现（publish.Publisher）不外泄，换实现不动调用面。
func (s *Scheduler) Publisher() contract.Publisher {
	s.pbOnce.Do(func() { s.pb = publish.New(host{s}) })
	return s.pb
}

// Publish 旁路面事件出口（对宿主/watchdog 公开）。
func (s *Scheduler) Publish(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) {
	s.Publisher().Publish(sessionID, caseID, stepID, typ, level, payload)
}

// PublishOperationAudited 工具面审计事件出口（对 runner 的 auditEmitter 公开）。
func (s *Scheduler) PublishOperationAudited(sessionID, caseID string, stepID uint64, toolName string,
	dec policy.Decision, mode policy.Mode) {
	s.Publisher().PublishOperationAudited(sessionID, caseID, stepID, toolName, dec, mode)
}

// 队列簇（queue 子包）。
func (s *Scheduler) queue() *queue.InputQueue {
	s.qOnce.Do(func() { s.q = queue.New(host{s}) })
	return s.q
}

// WatchCancelRequests 后台监听取消请求（bootstrap 周期任务）。
func (s *Scheduler) WatchCancelRequests(ctx context.Context, interval time.Duration) {
	s.queue().WatchCancelRequests(ctx, interval)
}

// 恢复簇（recovery 子包）：门面只给**窄接口**——恢复面自身的状态（取消注册表 +
// 启动锚点 + 锁）已随簇下沉，宿主不再持锁；宿主只保留对外 API 的薄转发。
//
// 锚点在首次访问时快照——New 已在此之前定格 bootedAt，零值构造的 Scheduler 快照到
// 零值，RecoverBootOrphans 见零锚点即返回（防零值锚点误收全量，见该方法注释）。
func (s *Scheduler) recovery() *recovery.Recovery {
	s.rcOnce.Do(func() { s.rc = recovery.NewRecovery(host{s}) })
	return s.rc
}

// BootedAt 进程启动锚点（恢复面索取：RecoverBootOrphans 的判据零点）。
func (s *Scheduler) BootedAt() time.Time { return s.bootedAt }

// Cancel 以默认原因（用户取消）触发协作取消。
func (s *Scheduler) Cancel(sessionID string) bool { return s.recovery().Cancel(sessionID) }

// CancelCause 以指定原因触发协作取消：ErrUserCancelled=用户停止（落 cancelled 终态）、
// ErrSteered=运行中接管（写环节摘要后回 created 续跑）。
func (s *Scheduler) CancelCause(sessionID string, cause error) bool {
	return s.recovery().CancelCause(sessionID, cause)
}

// RecoverApproved 审批中断恢复：编排进程死亡后 waiting_approval 会话永久搁浅——按会话
// 扫描收敛，语义见 recovery 包内 RecoverApproved 的完整注释。
func (s *Scheduler) RecoverApproved(ctx context.Context) error {
	return s.recovery().RecoverApproved(ctx)
}

// RecoverInterrupted 中断会话收敛：进程死亡留下的 running 会话按租约/停滞判据收敛。
func (s *Scheduler) RecoverInterrupted(ctx context.Context) error {
	return s.recovery().RecoverInterrupted(ctx)
}

// RecoverBootOrphans 启动孤儿回收：上次进程死亡留下的 running 会话，按启动锚点
// 宽限窗口收敛。
func (s *Scheduler) RecoverBootOrphans(ctx context.Context) error {
	return s.recovery().RecoverBootOrphans(ctx)
}

// 目标簇（target 子包）。
func (s *Scheduler) targetResolver() *target.TargetResolver {
	s.tgOnce.Do(func() { s.tg = target.New(host{s}) })
	return s.tg
}

// 后验校验簇（verify 子包）：门面只给**窄接口**（contract.Verifier）——治理闭环簇与
// 编排面都经它取，看不到本簇的具体类型。
func (s *Scheduler) Verifier() contract.Verifier {
	s.vfOnce.Do(func() { s.vf = verify.New(host{s}) })
	return s.vf
}

// ── 宿主侧计数 ────────────────────────────────────────────────────────

// dropped 丢事件计数自增（原子加一后返回新值）。
func (s *Scheduler) dropped() int64 { return s.eventsDropped.Add(1) }

// EventsDropped 事件落库失败累计（指标面直读）。
func (s *Scheduler) EventsDropped() int64 { return s.eventsDropped.Load() }
