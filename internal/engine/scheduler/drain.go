package scheduler

// 轮次排水（批次二百九十四，差距审计 P0-2「进程内无优雅排水」）：
//
// 现状定性：SIGTERM→ekit bootstrap 立即取消根 ctx+逆序关资源——在途轮瞬时被杀，
// 正是 sess-1010 事故形态在「计划内重启」路径上的复现（deploy-215.sh 的外置排水窗
// 只保护 rsync 发版一条路；docker stop/k8s 滚动都是 SIGTERM→10s→SIGKILL）。
//
// 双件配合把计划内重启变成「零孤儿零体验损失」：
//   - turn ctx 与根 ctx 取消脱钩（HandleTask/resumeApproved 顶部 context.WithoutCancel
//     保留值不保留取消传播）：根 ctx 死不再即时杀轮，用户取消/会话超时/接管等
//     轮内取消语义原样（WithCancelCause/WithTimeoutCause 仍在脱钩后的基座上）；
//   - 本文件 DrainTurns 是唯一收刀点：作为 bootstrap closer 注册（须注册在资源链
//     **最后**=逆序首个关停——mcp-pool/HTTP/DB 全程在供，轮内工具调用与事件落库不
//     断供），等在途轮自然收敛至预算超时，遗留轮按 ErrDrainDeadline 强制取消——
//     强制路径收尾走既有「进程停机」分支（留给启动对账秒级收敛），体验退化有界：
//     排水超时=存量语义，不更坏。
//
// 认领面零改动：dispatcher 的派发循环跟根 ctx 走，信号即停认领新轮（天然闸）。
// conf scheduler.drain_timeout（0=缺省 60s；负=整体关闭=存量语义，turn ctx 不脱钩）。

import (
	"context"
	"errors"
	"time"
)

// ErrDrainDeadline 排水预算耗尽的强制取消原因（收尾段按「进程停机」分支收敛：
// 不落终态留给启动对账——与根 ctx 取消的存量语义同归宿，仅留痕来源不同）。
var ErrDrainDeadline = errors.New("停机排水超时，轮次强制中断")

// DefaultDrainTimeout 缺省排水预算：覆盖绝大多数轮内余量（mock 轮秒级、真实诊断轮
// 单轮分钟级取 60s 有界等待）；部署侧 docker stop grace / k8s terminationGracePeriod
// 须 ≥ 本值+启动对账余量（deploy-215.sh 注释同口径）。
const DefaultDrainTimeout = 60 * time.Second

// activeTurns 在途轮计数（cancels registry 非空=有轮在跑）。
func (s *Scheduler) activeTurns() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.cancels)
}

// DrainTurns 排水收刀（bootstrap closer 体，ctx=ekit shutdown.Manager 的单任务预算）：
// 轮询等在途轮收敛；预算耗尽强制取消遗留轮。返回恒 nil（排水失败不阻断关停链）。
// 对账见 internal 测试 drain_internal_test.go 与 e2e A107（SIGTERM→轮跑完→进程退）。
func (s *Scheduler) DrainTurns(ctx context.Context) error {
	if s.d().DrainTimeout < 0 {
		return nil // 脱钩关闭态：turn ctx 仍随根 ctx 取消，无排水语义（存量行为）
	}
	if n := s.activeTurns(); n == 0 {
		s.logf("轮次排水：无在途轮，直接进入关停")
		return nil
	}
	s.logf("轮次排水开始：%d 轮在途，等待自然收敛（预算=%s）", s.activeTurns(), drainBudget(s.d().DrainTimeout))
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done(): // closer 预算耗尽（或关停链二次取消）：强制收刀
			left := s.activeTurns()
			if left > 0 {
				s.logf("轮次排水超时：%d 轮未收敛，按 %s 强制中断（留启动对账收敛）", left, ErrDrainDeadline)
				s.cancelAllTurns(ErrDrainDeadline)
			}
			return nil
		case <-ticker.C:
			if s.activeTurns() == 0 {
				s.logf("轮次排水完成：在途轮全部自然收敛")
				return nil
			}
		}
	}
}

// cancelAllTurns 强制取消全部在途轮（排水超时收刀用；快照后逐个调用，避免持锁调
// 回调——cancelCauseFunc 内部会触发收尾路径）。
func (s *Scheduler) cancelAllTurns(cause error) {
	s.mu.Lock()
	fns := make([]context.CancelCauseFunc, 0, len(s.cancels))
	for _, c := range s.cancels {
		fns = append(fns, c)
	}
	s.mu.Unlock()
	for _, c := range fns {
		c(cause)
	}
}

// drainBudget 排水预算解析（0=缺省；日志口径用）。
func drainBudget(d time.Duration) time.Duration {
	if d == 0 {
		return DefaultDrainTimeout
	}
	return d
}

// detachTurnCtx 轮次 ctx 与根 ctx 取消脱钩（批次二百九十四）：值保留、取消传播切断。
// DrainTimeout<0 时原样返回（存量语义）。导出面仅本包（HandleTask/resumeApproved 调用）。
func (s *Scheduler) detachTurnCtx(ctx context.Context) context.Context {
	if s.d().DrainTimeout < 0 {
		return ctx
	}
	return context.WithoutCancel(ctx)
}
