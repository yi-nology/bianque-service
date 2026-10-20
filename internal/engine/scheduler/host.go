package scheduler

// 宿主适配器：把 Scheduler 的**私有**能力面适配成各簇的 Core 契约。
//
// 为什么用适配器而不是让 Scheduler 直接实现契约：Scheduler 已有的公开方法名
// （Deps() Deps 返回值拷贝）与契约面（Base.Deps() *Deps 返回指针）**同名不同签名**，
// 直接实现就得改公开 API（外部 25 处引用）。适配器把两套命名空间隔开——
// 宿主私有面留在 Scheduler，簇只认契约。
//
// 这也是 agent-harness/contract 的做法：契约由「最小宿主」实现（见其
// contract_test.go 的 fakeRun/fakeSink），不要求生产宿主满足某个具体方法集。
import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/yi-nology/agent-harness/policy"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/experts"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/pressure"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/publish"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/queue"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/target"
)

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

// Flow 编排引擎面（供其他簇的 Core 契约索取；窄接口破环的宿主端点）。
func (h host) Flow() contract.Flow { return h.s.Flow() }

// Verifier 后验校验面（供治理闭环簇的 Core 契约索取）。
func (h host) Verifier() contract.Verifier { return h.s.Verifier() }

// Dispatcher 专家调度面（供通用顾问簇的 Core 契约索取：出域判定）。
func (h host) Dispatcher() contract.Dispatcher { return h.s.Dispatcher() }

// Planner 治理闭环面（供通用顾问簇的 Core 契约索取：建议交接要提审）。
func (h host) Planner() contract.Planner { return h.s.Planner() }

// TargetResolver 目标面（供澄清簇的 Core 契约索取：目标反问发起/迁移/消解）。
func (h host) TargetResolver() contract.TargetResolver { return h.s.targetResolver() }

// Generalist 通用顾问面（供澄清簇的 Core 契约索取：评估口径注记）。
func (h host) Generalist() contract.Generalist { return h.s.Generalist() }

// PressureHot 压力高水位闸（供上下文打包簇的 Core 契约索取：预折叠触发条件之一）。
func (h host) PressureHot(ctx context.Context, db *gorm.DB, sessionID string) bool {
	return h.s.pressure().PressureHot(ctx, db, sessionID)
}

// Queue 输入队列面（供恢复簇的 Core 契约索取：中断说明 + 排队清算）。
func (h host) Queue() contract.Queue { return h.s.queue() }

// Finalizer 收尾面（供恢复簇的 Core 契约索取：中断路径落终态）。
func (h host) Finalizer() contract.Finalizer { return h.s.finalize() }

// Compactor 上下文打包面（供收尾簇的 Core 契约索取：折叠旧结论 + 报告增量流）。
func (h host) Compactor() contract.Compactor { return h.s.Compactor() }

// Clarifier 澄清面（供后验校验簇的 Core 契约索取：督导续跑决策）。
func (h host) Clarifier() contract.Clarifier { return h.s.Clarifier() }

// PressureMonitor 压力计面（供编排簇的 Core 契约索取：窗口读数 + 上下文压力事件）。
func (h host) PressureMonitor() contract.PressureMonitor { return h.s.pressure() }

// Adjudicator 裁决面（供编排簇的 Core 契约索取：结论合议）。
func (h host) Adjudicator() contract.Adjudicator { return h.s.Adjudicator() }

// BootedAt 进程启动锚点（供恢复簇的 Core 契约索取：RecoverBootOrphans 判据零点）。
func (h host) BootedAt() time.Time { return h.s.bootedAt }

// Publisher 事件发布面（供其他簇的 Core 契约索取）。
func (h host) Publisher() contract.Publisher { return h.s.Publisher() }

// CancelCause 取消会话并附带原因（队列簇与恢复簇共用）。
func (h host) CancelCause(sessionID string, cause error) bool {
	return h.s.CancelCause(sessionID, cause)
}

// ── 专家调度簇（experts 子包）的宿主接线 ─────────────────────────────

// Dispatcher 专家调度面惰性访问器：零值 Scheduler 也可用（sync.Once 零值即就绪）。
//
// 返回**契约接口**（contract.Dispatcher）而非具体类型：跨簇只认契约，
// 具体实现（experts.Dispatcher）不外泄——换实现不动调用面。
func (s *Scheduler) Dispatcher() contract.Dispatcher {
	s.dpOnce.Do(func() { s.dp = experts.New(host{s}) })
	return s.dp
}

// IsChainInView 链视图成员判定（IntentRouter 出域层探针）。
func (s *Scheduler) IsChainInView(slug string) bool { return s.Dispatcher().IsChainInView(slug) }

// Flow 编排引擎面（供各簇 Core 契约索取）——窄接口破环的宿主端点。
func (s *Scheduler) Flow() contract.Flow { return s.flow() }

// ── 事件发布簇（publish 子包）的宿主接线 ─────────────────────────────

// Publisher 事件发布面惰性访问器：零值 Scheduler 也可用（sync.Once 零值即就绪）。
//
// 返回**契约接口**（contract.Publisher）而非具体类型：跨簇只认契约，
// 具体实现（publish.Publisher）不外泄——换实现不动调用面。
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

// ── 压力簇（pressure 子包）的宿主接线 ─────────────────────────────────

// pressure 惰性访问器：零值 Scheduler 也可用（sync.Once 零值即就绪）。
func (s *Scheduler) pressure() *pressure.PressureMonitor {
	s.pmOnce.Do(func() { s.pm = pressure.New(host{s}) })
	return s.pm
}

// ── 目标簇（target 子包）的宿主接线 ───────────────────────────────────

// targetResolver 惰性访问器：零值 Scheduler 也可用（sync.Once 零值即就绪）。
func (s *Scheduler) targetResolver() *target.TargetResolver {
	s.tgOnce.Do(func() { s.tg = target.New(host{s}) })
	return s.tg
}

// ── 队列簇（queue 子包）的宿主接线 ───────────────────────────────────

// queue 惰性访问器：零值 Scheduler 也可用（sync.Once 零值即就绪）。
func (s *Scheduler) queue() *queue.InputQueue {
	s.qOnce.Do(func() { s.q = queue.New(host{s}) })
	return s.q
}

// WatchCancelRequests 后台监听取消请求（bootstrap 周期任务）。
func (s *Scheduler) WatchCancelRequests(ctx context.Context, interval time.Duration) {
	s.queue().WatchCancelRequests(ctx, interval)
}

// dropped 丢事件计数自增（原子加一后返回新值）。
func (s *Scheduler) dropped() int64 { return s.eventsDropped.Add(1) }

// EventsDropped 事件落库失败累计（指标面直读）。
func (s *Scheduler) EventsDropped() int64 { return s.eventsDropped.Load() }
