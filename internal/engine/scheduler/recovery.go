package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime/debug"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/policy"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// 中断恢复（审批中断 / running 搁浅）、协作式取消、panic 就地收敛。

// recoverPanic 编排 panic 的就地收敛：报告/状态落终态 + 补审计事件，进程存活。
// 状态无条件迁 failed（from=""）：panic 点可能在任何迁移之前。
func (s *Scheduler) recoverPanic(ctx context.Context, sess *model.Session) {
	r := recover()
	if r == nil {
		return
	}
	perr := fmt.Errorf("编排内部错误(panic): %v", r)
	s.logf("session=%s %v\n%s", sess.SessionID, perr, debug.Stack())
	// panic 点 ctx 可能已取消（如工具层 panic 于取消竞态中）——终态写入用脱离 ctx 保证落库。
	dctx, dcancel := detachedCtx()
	defer dcancel()
	_ = repo.SetSessionFinalReport(dctx, s.d().DB, sess.SessionID, "## 会话失败\n\n"+perr.Error())
	_, _ = repo.UpdateSessionStatus(dctx, s.d().DB, sess.SessionID, "", model.SessionFailed)
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "error", map[string]any{"error": perr.Error()})
}

// Cancel 协作式取消运行中的会话：以 ErrUserCancelled 原因触发编排 ctx 中止
// （本副本注册表命中才算数）。返回 false = 会话不在本副本执行
// （cluster 下他副本编排中，或已结束/非运行态）。
func (s *Scheduler) Cancel(sessionID string) bool {
	return s.CancelCause(sessionID, ErrUserCancelled)
}

// CancelCause 以指定原因触发协作取消：ErrUserCancelled=用户停止（落 cancelled 终态）、
// ErrSteered=运行中接管（写环节摘要后回 created 续跑）。收尾按 Cause 分流（HandleTask 尾段）。
func (s *Scheduler) CancelCause(sessionID string, cause error) bool {
	s.mu.Lock()
	cancel := s.cancels[sessionID]
	s.mu.Unlock()
	if cancel == nil {
		return false
	}
	cancel(cause)
	return true
}

// recoverGrace 恢复宽限期：批准/驳回/过期的判定时间在该窗口内视为"活流程可能仍在处理"，不介入
// （活流程从决策到状态迁移是毫秒级；多副本下也以此避免与存活副本碰撞）。
const recoverGrace = 30 * time.Second

// RecoverApproved 审批中断恢复（实弹缺口 2026-09-08）：编排进程死亡后，waiting_approval 会话永久搁浅——
// 审批行不会自行推进，dispatcher 只认领 created 会话。按会话扫描收敛：
//   - 最新审批 approved 且 token 未核销（执行未开始）→ 重入执行尾段（executeAndVerify + 收敛）；
//   - 最新审批 expired/cancelled/rejected → deny by default 收敛为 failed（审计补事件）；
//   - pending → 活流程正在等待，跳过；token 已核销（执行中被打断）→ 不自动重跑（可能已有副作用），留人工。
//
// 恢复前有宽限期判定 + 会话状态条件迁移（waiting_approval→running 零行即放弃），多副本安全。
func (s *Scheduler) RecoverApproved(ctx context.Context) error {
	db := s.d().DB
	sessions, err := repo.ListSessionsByStatus(ctx, db, model.SessionWaitingApproval, 50)
	if err != nil {
		return err
	}
	now := time.Now()
	for i := range sessions {
		sess := &sessions[i]
		a, err := repo.LatestApprovalForSession(ctx, db, sess.SessionID)
		if err != nil || a == nil {
			continue
		}
		// 锚定时间：有决策时间用决策时间；expired/cancelled 无决策时间以截止时间锚定。
		decided := a.ExpiresAt
		if a.DecidedAt != nil {
			decided = *a.DecidedAt
		}
		if now.Sub(decided) < recoverGrace {
			continue // 宽限期内：活流程可能仍在处理
		}
		switch a.Status {
		case model.ApprovalApproved:
			if a.TokenUsedAt != nil {
				continue // 执行中被打断：不自动重跑
			}
			// 并行重入执行尾段：同步跑完一个会话的执行+验证（单步 120s 超时 × N 步 + 前后
			// 快照）会独占恢复循环数分钟，饿死其余搁浅会话的收敛。认领（条件迁移）在
			// resumeApproved 内完成，多副本/重入安全；停机时 goroutine 随 ctx 中止，
			// running 会话留给 RecoverInterrupted 按事件静默收敛。
			go s.resumeApproved(ctx, db, sess, a)
		case model.ApprovalExpired, model.ApprovalCancelled, model.ApprovalRejected:
			ok, err := repo.UpdateSessionStatus(ctx, db, sess.SessionID, model.SessionWaitingApproval, model.SessionRunning)
			if err != nil || !ok { // 他方已处理
				continue
			}
			_, _ = repo.TransitionStep(ctx, db, a.StepID, stepWaitingApproval, approvalToStep(a.Status))
			s.finishSessionFailed(ctx, sess, fmt.Errorf(
				"会话中断且审批已终态（%s）：按 deny by default 收敛，请重新发起", a.Status))
		default: // pending：活流程等待中
		}
	}
	return nil
}

// recoverStall 事件静默阈值：running 会话超过该时长无任何 bq_event（活跃编排即使在长步骤
// 期间，reasoning/tool_call/执行进度事件也在持续产生），判定编排已死。
const recoverStall = 10 * time.Minute

// recoverDeadOwner 他副本死主回收阈值（跨副本）：owner 非本副本的 running 会话静默超过
// 该时长才收敛。无实例心跳表时以事件静默近似存活——活跃副本会持续打事件，不会误伤；
// 死副本静默超阈后由任一存活副本收敛。是 recoverStall 的 3 倍，给慢步骤与网络抖动留余量。
const recoverDeadOwner = 30 * time.Minute

// RecoverInterrupted running 搁浅回收。语义取 deny by default：不做步骤级重放（诊断链重跑
// 会产生重复环节与二次审批，执行段可能有副作用），而是收敛为 failed 并写明恢复路径
// （用户可注入新输入续跑）。
// 两档阈值：
//   - owner 空/本副本：recoverStall（孤儿与本进程死亡，快速回收）；
//   - owner 为他副本：recoverDeadOwner（跨副本死主——此前永久搁浅，见 PHASE3_PLAN C-6 缺口）。
func (s *Scheduler) RecoverInterrupted(ctx context.Context) error {
	db := s.d().DB
	sessions, err := repo.ListAllRunningSessions(ctx, db, 50)
	if err != nil {
		return err
	}
	self := s.instanceID()
	now := time.Now()
	// 阈值经 conf cluster.recover_stall / recover_dead_owner 可配（双进程杀主实测/慢链路
	// 环境调档）；0=包内缺省 10m/30m。
	stall, deadOwner := recoverStall, recoverDeadOwner
	if d := s.d().RecoverStall; d > 0 {
		stall = d
	}
	if d := s.d().RecoverDeadOwner; d > 0 {
		deadOwner = d
	}
	for i := range sessions {
		sess := &sessions[i]
		mine := sess.Owner == "" || sess.Owner == self
		threshold := stall
		if !mine {
			threshold = deadOwner
		}
		last, err := repo.LastEventAt(ctx, db, sess.SessionID)
		if err != nil {
			continue
		}
		if last.IsZero() {
			last = sess.CreatedAt // 无事件（首个事件落库前即中断）：以创建时间锚定
		}
		if now.Sub(last) < threshold {
			continue
		}
		ok, err := repo.FinalizeSession(ctx, db, sess.SessionID, model.SessionRunning, model.SessionFailed,
			fmt.Sprintf("## 会话失败\n\n编排中断（进程重启或副本切换，事件静默超过 %s），按 deny by default 收敛为失败。请重新发起或注入新输入续跑。", threshold)+
				s.interruptedStepsNote(ctx, db, sess.SessionID))
		if err != nil || !ok { // 他方已处理
			continue
		}
		// 排队输入不跨中断存活（P1-1，对标 ZCode session_resumed 语义）：搁浅会话收敛
		// 时明示结算 admitted 残留——文本仍在 user_input 事件流，重新发起时历史不丢。
		_, _ = repo.SettleSessionInputs(ctx, db, sess.SessionID, repo.InputDiscarded, repo.InputReasonSessionResumed)
		by := "recovery"
		if !mine {
			by = "recovery:dead-owner"
		}
		s.settleOrphanRunningSteps(ctx, sess)
		s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "error",
			map[string]any{"error": "编排中断恢复：事件静默超阈，会话按失败收敛（by=" + by + "）"})
	}
	return nil
}

// resumeApproved 已批准未核销审批单的重入：条件迁移认领 → 审批环节补账 → 执行尾段 → 收敛。
func (s *Scheduler) resumeApproved(ctx context.Context, db *gorm.DB, sess *model.Session, a *model.Approval) {
	ok, err := repo.UpdateSessionStatus(ctx, db, sess.SessionID, model.SessionWaitingApproval, model.SessionRunning)
	if err != nil || !ok { // 他方已处理（多副本/重入竞争）
		return
	}
	// 协作式取消句柄（与 HandleTask 认领成功后注册同一语义）：恢复重入的执行段此前
	// 不注册——用户对此类会话调 Cancel 会得到「不在本副本执行」的误报，且已批准的
	// 执行段无法协作中止。
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	s.mu.Lock()
	s.cancels[sess.SessionID] = cancel
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.cancels, sess.SessionID)
		s.mu.Unlock()
	}()
	// 审批环节行补账（审计连续）：环节迁移 + 补发 decided 事件。
	_, _ = repo.TransitionStep(ctx, db, a.StepID, stepWaitingApproval, stepApproved)
	s.pubStepFinished(sess.SessionID, sess.CaseID, a.StepID, agents.ChangeControlSlug, stepApproved)
	s.pub(sess.SessionID, sess.CaseID, &a.StepID, eventbus.EventApprovalDecided, "info",
		map[string]any{"approval_id": a.ApprovalID, "status": model.ApprovalApproved, "by": "recovery"})

	var plan protocol.Report
	if err := json.Unmarshal(a.PlanReport, &plan); err != nil {
		s.finishSessionFailed(ctx, sess, fmt.Errorf("恢复失败：方案快照解析: %w", err))
		return
	}
	planStepID := uint64(0)
	if apStep, err := repo.GetStep(ctx, db, a.StepID); err == nil && apStep.ParentStepID != nil {
		planStepID = *apStep.ParentStepID // 执行环节挂在 heal-plan 步之下
	}
	if policy.Normalize(sess.PolicyMode) == policy.ModePlan {
		// 计划模式恢复（批准落库后、状态切换前进程中断的窗口）：与活流程同语义——
		// 方案获批不执行（spec 2026-09-14-policy-modes-audit-gate §6），token 不消费。
		// 恢复路径不得比活流程更宽，否则「只出计划」承诺被一次重启击穿。
		s.finishRecoveredSession(db, sess, s.finalizePlanOnly(&plan))
		return
	}
	status, token, _, err := s.d().Gate.AwaitDecision(ctx, a.ApprovalID) // approved → 立即返回推导 token
	if err != nil || status != model.ApprovalApproved {
		s.finishSessionFailed(ctx, sess, fmt.Errorf("恢复失败：审批凭据不可用（status=%s err=%v）", status, err))
		return
	}
	final, xerr := s.executeAndVerify(ctx, sess, planStepID, a.ApprovalID, &plan, token)
	if xerr != nil {
		switch {
		case context.Cause(ctx) == ErrUserCancelled:
			// 用户在恢复执行段中取消：落 cancelled 终态（detached——编排 ctx 已取消）。
			s.finalizeCancelled(db, sess, map[string]any{"error": xerr.Error()})
		case context.Cause(ctx) == ErrSteered:
			// 运行中接管：环节摘要作本轮报告、回 created 让 dispatcher 以接管消息开新一轮。
			dctx, dcancel := detachedCtx()
			defer dcancel()
			_, _ = s.finalizeSteered(dctx, db, sess)
		case ctx.Err() != nil:
			// 进程停机：不落终态——running 留给 RecoverInterrupted 按事件静默收敛。
		default:
			s.finishSessionFailed(ctx, sess, xerr)
		}
		return
	}
	// 收尾写走 detached：终态写与取消落地之间的窗口内 ctx 取消会让 GORM 中止查询，
	// 会话滞留 running 被恢复循环误判 failed（与 HandleTask 成功收尾段同防护）。
	s.finishRecoveredSession(db, sess, final)
}

// finishRecoveredSession 恢复重入的成功收尾（detached 写终态，防取消窗口；plan 模式
// 恢复分支与执行恢复段共用）。
func (s *Scheduler) finishRecoveredSession(db *gorm.DB, sess *model.Session, final *protocol.Report) {
	dctx, dcancel := detachedCtx()
	defer dcancel()
	if _, ferr := repo.FinalizeSession(dctx, db, sess.SessionID, model.SessionRunning, model.SessionSucceeded, protocol.Render(final)); ferr != nil {
		s.logf("恢复收尾终态落库失败 session=%s: %v", sess.SessionID, ferr)
	}
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "info", map[string]any{"status": model.SessionSucceeded})
}

// finishSessionFailed 恢复路径的失败收敛（与 HandleTask 错误尾段同语义；报告+状态单事务）。
// 同步结算悬挂的 running 环节行——恢复收敛只落会话终态会让环节行永久滞留 running，
// 时间线出现永不停止的「卡顿条」（215 真机「终态语义不一致」实相，2026-09-21 收口）。
func (s *Scheduler) finishSessionFailed(ctx context.Context, sess *model.Session, err error) {
	_, _ = repo.FinalizeSession(ctx, s.d().DB, sess.SessionID, model.SessionRunning, model.SessionFailed, "## 会话失败\n\n"+err.Error())
	s.settleOrphanRunningSteps(ctx, sess)
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "error", map[string]any{"error": err.Error()})
}

// settleOrphanRunningSteps 会话收敛后把仍处 running 的环节行批量收 failed
// （事件静默/进程死亡时环节迁移没跑完的残留）。
func (s *Scheduler) settleOrphanRunningSteps(ctx context.Context, sess *model.Session) {
	n, err := repo.FailRunningSteps(ctx, s.d().DB, sess.SessionID, "编排中断恢复：会话已按失败收敛")
	if err != nil {
		s.logf("恢复收敛结算悬挂环节失败 session=%s: %v", sess.SessionID, err)
		return
	}
	if n > 0 {
		s.logf("恢复收敛结算悬挂环节 session=%s 收敛 %d 行", sess.SessionID, n)
	}
}
