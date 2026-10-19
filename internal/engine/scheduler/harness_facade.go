package scheduler

// harness 门面：调度机制已下沉 agent-harness，本文件只做**零成本再导出**。
//
// 抽取原则（与 internal/engine/dispatch/guard.go 同款）：**实现归内核，调用面留宿主**。
// 调度器有 18 处 SystemReminder、32 处 PendingState、11 处 DrainTurns 调用点——
// 逐个改写调用点会把一次「搬实现」变成一次「改行为」，风险与收益不成比例。
// 类型用别名（type X = harness.Y，编译期同一类型）、函数用薄包装，实现全部在 harness，
// 本文件不含任何机制逻辑。
//
// 各机制的内核包：
//   - agent-harness/delta    增量节流（(kind,iteration) 键控 + 确定性收口扫序）
//   - agent-harness/pending  反问/消歧挂起态的结构化载体（单一编码入口 + 宽容解码）
//   - agent-harness/reminder 系统注入提示的防伪包裹通道
//   - agent-harness/drain    优雅排水（等待自然收敛 + 预算耗尽强制收刀）
//
// 待办（下一批）：机制面继续下沉时，本文件随之内收；调用点改造应作为独立批次，
// 每批跑全量 e2e——不要与「搬实现」混在同一批。

import (
	"context"
	"time"

	hdelta "github.com/yi-nology/agent-harness/delta"
	hdrain "github.com/yi-nology/agent-harness/drain"
	hpending "github.com/yi-nology/agent-harness/pending"
	hreminder "github.com/yi-nology/agent-harness/reminder"
)

// ── delta：增量节流 ──────────────────────────────────────────────

type (
	deltaPacer = hdelta.Pacer
	deltaPub   = hdelta.Pub
)

func newDeltaPacer() *deltaPacer { return hdelta.New() }

// ── pending：挂起态载体 ──────────────────────────────────────────

type PendingState = hpending.State

var (
	EncodePending     = hpending.Encode
	ParsePendingState = hpending.Parse
)

// pending kinds（决策链词表，宿主资产——内核不认识这些取值）。
const (
	pendingDisambig = "disambig" // 裸消歧关键词：下一轮按 ResolveClarify 分支衔接
	pendingTerm     = "term"     // 标准化反问待消解
	pendingDone     = "done"     // 标准化反问已消解：同词条命中期间持续抑制
	pendingTarget   = "target"   // 目标确认反问（Stage 推进）
)

// pendingColumnValue 决策挂起值落列前的归一：term/target 路径的 Decision.Clarify 已是
// EncodePending 产物；消歧路径携带裸关键词（intent_routed/clarify_requested 事件 payload
// 同消费该字段，协议保持裸词）——落列统一包成 disambig JSON，列内容恒 JSON。
func pendingColumnValue(clarify string) string {
	return hpending.ColumnValue(clarify, pendingDisambig)
}

// ── reminder：系统注入防伪包裹 ──────────────────────────────────

var (
	SystemReminder       = hreminder.Wrap
	sanitizeReminderBody = hreminder.SanitizeBody
)

// ── drain：优雅排水 ─────────────────────────────────────────────

var (
	ErrDrainDeadline    = hdrain.ErrDeadline
	DefaultDrainTimeout = hdrain.DefaultTimeout
)

// drainBudget 排水预算解析（0=缺省；日志口径用）。
func drainBudget(d time.Duration) time.Duration { return hdrain.Budget(d) }

// turnRegistry 让 Scheduler 满足 drain.Turns 的最小能力面（计数 + 批量取消）。
// 计数与批量取消的实现已随取消注册表下沉到 recovery 子结构（该表与其锁同生命周期）。
type turnRegistry struct{ s *Scheduler }

func (r turnRegistry) Active() int           { return r.s.recovery().activeTurns() }
func (r turnRegistry) CancelAll(cause error) { r.s.recovery().cancelAllTurns(cause) }

// DrainTurns 排水收刀（bootstrap closer 体，ctx=ekit shutdown.Manager 的单任务预算）：
// 轮询等在途轮收敛；预算耗尽强制取消遗留轮。返回恒 nil（排水失败不阻断关停链）。
// 对账见本包 drain_internal_test.go 与 e2e A107（SIGTERM→轮跑完→进程退）。
func (s *Scheduler) DrainTurns(ctx context.Context) error {
	// drain.Drain 已由并行会话改为 logx 结构化留痕（3 参，无 logf 回调）——
	// 适配此处签名，不再从宿主注入日志函数。
	hdrain.Drain(ctx, turnRegistry{s}, s.d().DrainTimeout)
	return nil
}

// detachTurnCtx 轮次 ctx 与根 ctx 取消脱钩（批次二百九十四）：值保留、取消传播切断。
// DrainTimeout<0 时原样返回（存量语义）。导出面仅本包（HandleTask/resumeApproved 调用）。
func (s *Scheduler) detachTurnCtx(ctx context.Context) context.Context {
	return hdrain.DetachCtx(ctx, s.d().DrainTimeout)
}
