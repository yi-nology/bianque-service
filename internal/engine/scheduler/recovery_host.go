package scheduler

// 恢复簇（recovery 子包）的宿主接线。
//
// 门面只给**窄接口**——恢复面自身的状态（取消注册表 + 启动锚点 + 锁）已随簇下沉，
// 宿主不再持锁；宿主只保留对外 API（Cancel / CancelCause / Recover*）的薄转发。

import (
	"context"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/recovery"
)

// recovery 惰性访问器：零值 Scheduler 也可用（sync.Once 零值即就绪）。锚点在首次
// 访问时快照——New 已在此之前定格 bootedAt，零值构造的 Scheduler 快照到零值，
// RecoverBootOrphans 见零锚点即返回（防零值锚点误收全量，见该方法注释）。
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
