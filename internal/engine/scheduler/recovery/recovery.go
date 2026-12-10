package recovery

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime/debug"
	"sync"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	ekiterrors "github.com/oekit/pkg/errors"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/publish"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/toolgate/policy"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
	kreconcile "github.com/yi-nology/goagent-kernel/reconcile"
)

// 中断恢复（审批中断 / running 搁浅）、协作式取消、panic 就地收敛。
//
// 子结构化（god object 分解 · 第 4 簇：recovery 14 方法 / 3 处自有状态）。
//
// 与前几簇的差别：**状态也一并下沉**。mu / cancels / bootedAt 三个字段此前挂在
// Scheduler 上，但它们的全部读写者（Cancel/CancelCause、trackCancel、activeTurns、
// cancelAllTurns、RecoverBootOrphans）都只服务本簇——留在宿主等于把簇的内部状态
// 暴露给其余方法。下沉后 Scheduler 不再持锁，簇的并发面自封闭。
//
// 零值可用：本仓约定 Scheduler 零值可用（测试直构 &Scheduler{} 绕过 New），故
// cancels map 惰性初始化，New 与零值两条路径行为一致。
type Core interface {
	contract.PublisherAware // Deps() + Logf/LogWarn + Publisher()
	// Planner 治理闭环面（恢复已批准会话：重提审 + 受审执行）。
	Planner() contract.Planner
	// Finalizer 收尾面（中断路径落终态：终态协议单源在收尾面）。
	Finalizer() contract.Finalizer
	// Queue 输入队列面（中断说明 + 排队清算）。
	Queue() contract.Queue
	// BootedAt 进程启动锚点（RecoverBootOrphans 的判据零点；New 时定格）。
	BootedAt() time.Time
}

// Recovery 恢复面：协作式取消注册表 + 启动锚点 + 三条中断收敛路径。
type Recovery struct {
	c Core

	mu      sync.Mutex
	cancels map[string]context.CancelCauseFunc // 运行中会话的协作式取消句柄

	bootedAt time.Time // 进程启动锚点（RecoverBootOrphans 的判据零点；New 时定格）
}

// NewRecovery 构造恢复面（宿主适配器接线点）。bootedAt 取宿主锚点快照——
// 零值构造的 Scheduler 快照到零值，RecoverBootOrphans 见零锚点即返回
// （防零值锚点误收全量，见该方法注释）。
func NewRecovery(c Core) *Recovery {
	return &Recovery{c: c, bootedAt: c.BootedAt()}
}

// flushFinalizeOutbox 终态事件 Outbox 补做（kernel #272：恢复循环每轮开始先补做）。
// 失败只留痕：补做是幂等的好事，不能让它把一次 DB 抖动放大成恢复面故障。
func (r *Recovery) flushFinalizeOutbox(ctx context.Context, db *gorm.DB) {
	if n, err := publish.DeliverFinalizeOutbox(ctx, db, r.c.Publisher()); err != nil {
		r.c.Logf("终态事件 Outbox 补做失败（行保留，下轮重试）: %v", err)
	} else if n > 0 {
		r.c.Logf("终态事件 Outbox 补做 %d 条（中断窗口内提交未投递的终态事件）", n)
	}
}

// recoverPanic 编排 panic 的就地收敛：报告/状态落终态 + 补审计事件，进程存活。
// 状态无条件迁 failed（from=""）：panic 点可能在任何迁移之前。
func (r *Recovery) RecoverPanic(ctx context.Context, sess *model.Session) {
	rec := recover()
	if rec == nil {
		return
	}
	perr := ekiterrors.Newf("编排内部错误(panic): %v", rec)
	r.c.Logf("session=%s %v\n%s", sess.SessionID, perr, debug.Stack())
	// panic 点 ctx 可能已取消（如工具层 panic 于取消竞态中）——终态写入用脱离 ctx 保证落库。
	dctx, dcancel := contract.DetachedCtx()
	defer dcancel()
	_ = repo.SetSessionFinal(dctx, r.c.Deps().DB, sess.SessionID, "## 会话失败\n\n"+perr.Error(), nil)
	_, _ = repo.UpdateSessionStatus(dctx, r.c.Deps().DB, sess.SessionID, "", model.SessionFailed)
	// 轮括号收口（批次二百八十四）：panic 出口的 turn_ended 由本路径关闭（HandleTask 的
	// defer 对 ("", nil) 返回静默，避免与本处双写）。
	r.c.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventTurnEnded, "error",
		map[string]any{"status": model.SessionFailed, "closed_by": "panic", "error": perr.Error()})
	r.c.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "error", map[string]any{"error": perr.Error()})
}

// Cancel 协作式取消运行中的会话：以 contract.ErrUserCancelled 原因触发编排 ctx 中止
// （本副本注册表命中才算数）。返回 false = 会话不在本副本执行
// （cluster 下他副本编排中，或已结束/非运行态）。
func (r *Recovery) Cancel(sessionID string) bool {
	return r.CancelCause(sessionID, contract.ErrUserCancelled)
}

// CancelCause 以指定原因触发协作取消：contract.ErrUserCancelled=用户停止（落 cancelled 终态）、
// contract.ErrSteered=运行中接管（写环节摘要后回 created 续跑）。收尾按 Cause 分流（HandleTask 尾段）。
func (r *Recovery) CancelCause(sessionID string, cause error) bool {
	r.mu.Lock()
	cancel := r.cancels[sessionID]
	r.mu.Unlock()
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
// 审批行不会自行推进，contract.Dispatcher 只认领 created 会话。按会话扫描收敛：
//   - 最新审批 approved 且 token 未核销（执行未开始）→ 重入执行尾段（executeAndVerify + 收敛）；
//   - 最新审批 expired/cancelled/rejected → deny by default 收敛为 failed（审计补事件）；
//   - pending → 活流程正在等待，跳过；token 已核销（执行中被打断）→ 不自动重跑（可能已有副作用），留人工。
//
// 恢复前有宽限期判定 + 会话状态条件迁移（waiting_approval→running 零行即放弃），多副本安全。
func (r *Recovery) RecoverApproved(ctx context.Context) error {
	db := r.c.Deps().DB
	sessions, err := repo.ListSessionsByStatus(ctx, db, model.SessionWaitingApproval, 50)
	if err != nil {
		return err
	}
	now := time.Now()
	for i := range sessions {
		sess := &sessions[i]
		a, err := repo.NewStore(db).Approvals.LatestForSession(ctx, sess.SessionID)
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
			go r.resumeApproved(ctx, db, sess, a)
		case model.ApprovalExpired, model.ApprovalCancelled, model.ApprovalRejected:
			ok, err := repo.UpdateSessionStatus(ctx, db, sess.SessionID, model.SessionWaitingApproval, model.SessionRunning)
			if err != nil || !ok { // 他方已处理
				continue
			}
			_, _ = repo.TransitionStep(ctx, db, a.StepID, contract.StepWaitingApproval, contract.ApprovalToStep(a.Status))
			r.finishSessionFailed(ctx, sess, ekiterrors.Newf(
				"会话中断且审批已终态（%s）：按 deny by default 收敛为失败。该轮已结束；"+
					"若继续追问会重开新轮并重新分析（届时本结论会被新轮结论替换）", a.Status))
		default: // pending：活流程等待中
		}
	}
	return nil
}

// recoverStall 事件静默阈值：running 会话超过该时长无任何 bq_event（活跃编排即使在长步骤
// 期间，reasoning/tool_call/执行进度事件也在持续产生），判定编排已死。
const recoverStall = 10 * time.Minute

// recoverDeadOwner 他副本死主回收阈值（跨副本、无心跳行的回落路径）：owner 非本副本且
// 心跳表无该副本行（存量版本副本/心跳面读失败降级）时，以事件静默近似存活——活跃副本
// 会持续打事件，不会误伤；死副本静默超阈后由任一存活副本收敛。是 recoverStall 的 3 倍，
// 给慢步骤与网络抖动留余量。
const recoverDeadOwner = 30 * time.Minute

// recoverLease 心跳租约缺省 TTL（批次一百三十三）：他副本 last_beat 超过该时长即判死，
// 名下 running 会话不等事件静默直接回收（打点间隔 15s，容忍 3 拍丢失）。conf
// cluster.lease_ttl 可调（0=缺省，负=关闭心跳判定回落纯事件静默）。长步骤（大 LLM
// 调用/慢工具）期间事件可能静默数分钟，心跳是主动续约——存活副本名下的会话不再被
// 他副本按静默阈值误收，死副本的会话回收也从「等满 30m 静默」提前到「租约过期+宽限」。
const recoverLease = 60 * time.Second

// RecoverInterrupted running 搁浅回收。语义取 deny by default：不做步骤级重放（诊断链重跑
// 会产生重复环节与二次审批，执行段可能有副作用），而是收敛为 failed 并写明恢复路径
// （用户可注入新输入续跑）。
// 判定分两路（批次一百三十三）：
//   - owner=本副本/空：事件静默（recoverStall）——hostname 稳定的副本重启后旧孤儿由
//     自己按此路收割（心跳新鲜的是「新进程」，它没有旧编排的取消句柄，心跳免检只适用
//     于他副本，自副本走静默恰是重启孤儿的安全网）；
//   - owner=他副本：先看心跳租约——心跳行存在且新鲜（含租约刚过期的重启重打宽限窗）
//     则免检；租约过期则不等事件静默立即回收；无心跳行（存量副本/心跳面降级）回落
//     事件静默（recoverDeadOwner）。
func (r *Recovery) RecoverInterrupted(ctx context.Context) error {
	db := r.c.Deps().DB
	// 终态事件 Outbox 补做（kernel #272：恢复循环每轮开始先补做——进程重启或上一轮
	// 「Finalize 已提交、投递未完成」留下的行无需宿主额外接线就会重试）。失败留痕不阻断：
	// 补做是幂等的好事，不能让它把一次 DB 抖动放大成恢复面故障。
	r.flushFinalizeOutbox(ctx, db)
	sessions, err := repo.ListAllRunningSessions(ctx, db, 50)
	if err != nil {
		return err
	}
	self := r.c.Deps().InstanceID
	now := time.Now()
	// 阈值经 conf cluster.recover_stall / recover_dead_owner / lease_ttl 可配（双进程杀主
	// 实测/慢链路环境调档）；0=包内缺省 10m/30m/60s，lease_ttl 负=关闭心跳面。
	stall, deadOwner := recoverStall, recoverDeadOwner
	if d := r.c.Deps().RecoverStall; d > 0 {
		stall = d
	}
	if d := r.c.Deps().RecoverDeadOwner; d > 0 {
		deadOwner = d
	}
	lease := recoverLease
	if d := r.c.Deps().LeaseTTL; d != 0 {
		lease = d
	}
	// 心跳面读失败降级为 nil=全体走事件静默判定（存量行为），恢复不因观测面抖动停摆。
	var beats map[string]time.Time
	if lease > 0 {
		beats, err = repo.ListInstanceBeats(ctx, db)
		if err != nil {
			beats = nil
		}
	}
	for i := range sessions {
		sess := &sessions[i]
		mine := sess.Owner == "" || sess.Owner == self
		threshold := stall
		if !mine {
			threshold = deadOwner
		}
		// 心跳租约判定（仅他副本）：判据单源 = kernel reconcile.JudgeLease
		// （kernel#165 下沉，批次五百六十九收编）——LeaseLive 免检、LeaseExpired
		// 跳过静默检查直接回收、LeaseNoRow 回落事件静默。
		leaseDead := false
		if !mine {
			switch kreconcile.JudgeLease(beats, sess.Owner, now, lease, recoverGrace) {
			case kreconcile.LeaseLive:
				continue // 心跳新鲜或租约刚过期（重启副本重打窗口内）：活编排名下免检
			case kreconcile.LeaseExpired:
				leaseDead = true
			}
		}
		if !leaseDead {
			last, err := repo.LastEventAt(ctx, db, sess.SessionID)
			if err != nil {
				continue
			}
			if last.IsZero() {
				last = sess.CreatedAt // 无事件（首个事件落库前即中断）：以创建时间锚定
			}
			if !kreconcile.Stalled(last, now, threshold) {
				continue
			}
		}
		cause := fmt.Sprintf("编排中断（进程重启或副本切换，事件静默超过 %s）", threshold)
		by := "recovery"
		if leaseDead {
			cause = fmt.Sprintf("编排中断（Owner 副本心跳丢失超过 %s）", lease+recoverGrace)
			by = "recovery:dead-lease"
		} else if !mine {
			by = "recovery:dead-owner"
		}
		r.reclaimInterrupted(ctx, sess, cause, by)
	}
	r.recoverDeadPaused(ctx, db, self, beats, lease, now)
	return nil
}

// recoverDeadPaused 暂停态的死副本收敛（#28）：paused 不在 running 扫描内，而暂停
// 本来就**无事件**——不能用事件静默判死（会误杀合法暂停）。判据只认心跳租约：
// 他副本名下的 paused 且租约过期/无心跳 → 收敛（与 running 的 dead-owner 同语义）；
// 本副本/无主的 paused 是合法活态，重启孤儿由 RecoverBootOrphans 按启动锚点收。
// lease<=0（心跳面关闭）时无法判定，留给启动对账/人工——宁可不收也不误杀。
func (r *Recovery) recoverDeadPaused(ctx context.Context, db *gorm.DB, self string,
	beats map[string]time.Time, lease time.Duration, now time.Time) {
	if lease <= 0 {
		return
	}
	sessions, err := repo.ListAllPausedSessions(ctx, db, 50)
	if err != nil {
		return
	}
	for i := range sessions {
		sess := &sessions[i]
		if sess.Owner == "" || sess.Owner == self {
			continue
		}
		if kreconcile.JudgeLease(beats, sess.Owner, now, lease, recoverGrace) != kreconcile.LeaseExpired {
			continue
		}
		r.reclaimInterrupted(ctx, sess,
			fmt.Sprintf("编排中断（暂停期间 Owner 副本心跳丢失超过 %s）", lease+recoverGrace),
			"recovery:dead-lease-paused")
	}
}

// RecoverBootOrphans 启动孤儿对账（批次二百八十四，sess-1010 发版重启卡死在案的根治面）：
// 进程启动即替代同 instanceID 的上一具尸体——此刻名下 running 会话定义性地是孤儿（上一
// 进程已死，不会再产出任何事件），无须等 recoverStall 事件静默（缺省 10m）才定性。旧路径
// 下这段窗口正是「后继输入排队死锁」的体验来源：会话卡 running、注入只进队列无人消费。
// 判据：owner=本副本/空 + running + 最后事件早于本进程启动锚点（boot 后仍有事件产生=
// 本进程或同标识存活进程在推进，天然免检）。收敛语义与 RecoverInterrupted 完全一致。
//   - 双进程重叠窗口的静默长步骤存在误收面（常规路径有 recoverStall 缓冲）——生产单副本
//     rsync 发版（杀旧起新无重叠）不受影响；conf cluster.recover_boot_grace 正值=额外宽限
//     （last_event < boot-grace 才收），负=整体关闭（回落纯静默路径）。
//   - waiting_approval 不在本对账面：RecoverApproved 每 15s 扫描且自带 30s 宽限，够快。
//   - 直构 &Scheduler{}（tests）无启动锚点：直接返回，防零值锚点误收全量。
func (r *Recovery) RecoverBootOrphans(ctx context.Context) error {
	if r.c.Deps().RecoverBootGrace < 0 {
		return nil // conf 显式关闭：回落常规恢复循环（事件静默路径）
	}
	if r.bootedAt.IsZero() {
		return nil
	}
	db := r.c.Deps().DB
	// 终态事件 Outbox 补做（kernel #272：与 RecoverInterrupted 同款，每轮开始先补做）。
	r.flushFinalizeOutbox(ctx, db)
	sessions, err := repo.ListAllRunningSessions(ctx, db, 200)
	if err != nil {
		return err
	}
	self := r.c.Deps().InstanceID
	// 判据单源 = kernel reconcile.OrphanAtBoot（kernel#165 下沉，批次五百六十九收编）：
	// 零值 boot / 负 grace 一律 false（「无法判定」不得写成「是孤儿」），边界严格小于。
	for i := range sessions {
		sess := &sessions[i]
		if sess.Owner != "" && sess.Owner != self {
			continue // 他副本名下：归 RecoverInterrupted 心跳/静默判定管
		}
		last, err := repo.LastEventAt(ctx, db, sess.SessionID)
		if err != nil {
			continue
		}
		if last.IsZero() {
			last = sess.CreatedAt // 无事件（首个事件落库前即中断）：以创建时间锚定
		}
		if !kreconcile.OrphanAtBoot(last, r.bootedAt, r.c.Deps().RecoverBootGrace) {
			continue
		}
		r.reclaimInterrupted(ctx, sess,
			fmt.Sprintf("编排中断（发版重启孤儿，启动对账回收；最后事件 %s，本进程启动 %s）",
				last.Format(time.RFC3339), r.bootedAt.Format(time.RFC3339)),
			"boot-reconcile")
	}
	// #28 暂停态重启孤儿：paused 不在 running 扫描内，但本副本重启后旧的暂停已无
	// 执行协程（没人轮询 DB 状态）——启动锚点后无事件即孤儿，与 running 同判据收敛。
	// 活进程里的合法暂停最后事件（session_paused）晚于启动锚点，不会被误收。
	pausedSessions, perr := repo.ListAllPausedSessions(ctx, db, 200)
	if perr != nil {
		return nil
	}
	for i := range pausedSessions {
		sess := &pausedSessions[i]
		if sess.Owner != "" && sess.Owner != self {
			continue
		}
		last, err := repo.LastEventAt(ctx, db, sess.SessionID)
		if err != nil {
			continue
		}
		if last.IsZero() {
			last = sess.CreatedAt
		}
		if !kreconcile.OrphanAtBoot(last, r.bootedAt, r.c.Deps().RecoverBootGrace) {
			continue
		}
		r.reclaimInterrupted(ctx, sess,
			fmt.Sprintf("编排中断（暂停期间发版重启，启动对账回收；最后事件 %s，本进程启动 %s）",
				last.Format(time.RFC3339), r.bootedAt.Format(time.RFC3339)),
			"boot-reconcile-paused")
	}
	return nil
}

// reclaimInterrupted 中断会话的统一收敛体（RecoverInterrupted 事件静默路径与
// RecoverBootOrphans 启动对账路径共用）：failed 终态+恢复说明报告+排队明示结算+悬挂环节
// 收敛+turn_ended 轮括号关闭+session_finished 事件（批次二百八十四收编）。by=恢复路径
// 标识（recovery|recovery:dead-lease|recovery:dead-owner|boot-reconcile）。返回 false=
// 他方已处理（条件迁移零行）。
func (r *Recovery) reclaimInterrupted(ctx context.Context, sess *model.Session, cause, by string) bool {
	// 只收敛仍在途的会话（#28 起含 paused）：终态/审批挂起不是本函数的对象——存量
	// 语义靠「条件迁移零行」实现，显式前置判定保留同一保证且不依赖 from==to 的
	// 行数歧义（failed→failed 会命中行，不能当「他方已收敛」）。
	if sess.Status != model.SessionRunning && sess.Status != model.SessionPaused {
		return false
	}
	// 中断自动续跑（批695，conf cluster.resume_interrupted，缺省关）：开=先把中断现场
	// 交回下一轮（轮级续跑）。接不住（预算耗尽/状态竞争/输入写入失败）一律回落失败
	// 收敛——收敛兜底不能被续跑开关吃掉。
	if r.c.Deps().ResumeInterrupted && r.resumeInterrupted(ctx, sess, cause, by) {
		return true
	}
	return r.finalizeInterrupted(ctx, sess, cause, by)
}

// finalizeInterrupted 中断失败收敛（存量语义）：deny by default 落 failed + 排队输入
// 明示结算 + 悬挂环节收账 + 双事件留痕。
func (r *Recovery) finalizeInterrupted(ctx context.Context, sess *model.Session, cause, by string) bool {
	// 起点用**读到的当前态**（#28）：暂停中被判死/重启孤儿从 paused 收敛，不能只认 running。
	ok, err := repo.FinalizeSession(ctx, r.c.Deps().DB, sess.SessionID, sess.Status, model.SessionFailed,
		"## 会话失败\n\n"+cause+"，按 deny by default 收敛为失败。该轮已结束；"+
			"若继续追问会重开新轮并重新分析（届时本结论会被新轮结论替换）。"+
			r.c.Queue().InterruptedStepsNote(ctx, r.c.Deps().DB, sess.SessionID, true), nil)
	if err != nil || !ok { // 他方已处理
		return false
	}
	// 排队输入不跨中断存活（P1-1，对标 ZCode session_resumed 语义）：搁浅会话收敛
	// 时明示结算 admitted 残留——文本仍在 user_input 事件流，重新发起时历史不丢。
	_, _ = repo.SettleSessionInputs(ctx, r.c.Deps().DB, sess.SessionID, repo.InputDiscarded, repo.InputReasonSessionResumed)
	r.settleOrphanRunningSteps(ctx, sess, orphanStepSettledFailedNote)
	r.c.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventTurnEnded, "error",
		map[string]any{"status": model.SessionFailed, "closed_by": by})
	r.c.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "error",
		map[string]any{"error": "编排中断恢复：会话按失败收敛（by=" + by + "）"})
	return true
}

// resumeInterrupted 中断自动续跑（批695）：running → created + 注入续跑说明，让派发面
// 认领下一轮继续。
//
// # 与失败收敛的取舍（写在这里，因为这是产品语义）
//
//   - 失败收敛（存量）：该轮结束，用户追问才重开；本轮未收口的工具调用留在账本 /
//     副作用闸里无人推进（变更类未知 Key 会一直阻塞）。
//   - 续跑：新一轮把中断现场交回模型（历史里已有已完成步骤的产物）；账本按**环节**
//     作用域，新一轮是新环节 ⇒ 旧环节的未收口调用不会被误注入到新上下文（这正是
//     账本作用域设计的意义）；旧环节的未知 Key 由 effect-adjudicate 周期裁决。
//   - 这是**轮级**续跑，不是字节级环节重放（悬挂环节行已按失败收账）。真正的字节级
//     续跑需要环节级 checkpoint + 流程重入，另立项。
//   - 反复中断由自动续跑预算兜底（与 finalize 的 continued 同源计数），达限回落失败。
//
// # 事件口径
//
// 只发 turn_ended{warn, status=failed, closed_by, resumed=true}：本轮确实异常结束；
// **不发** session_finished——会话没有终态，下一轮收尾时自有终态事件（发 failed 会
// 让 UI/指标把一次续跑记成失败终态）。
func (r *Recovery) resumeInterrupted(ctx context.Context, sess *model.Session, cause, by string) bool {
	db := r.c.Deps().DB
	if _, ok := r.c.Queue().BudgetState(sess); !ok {
		return false // 续跑预算/开关不允许：回落失败收敛
	}
	// 起点用读到的当前态（running 或 #28 paused）：暂停中进程死亡同样按中断续跑。
	ok, err := repo.UpdateSessionStatus(ctx, db, sess.SessionID, sess.Status, model.SessionCreated)
	if err != nil || !ok {
		return false // 状态竞争/写失败：回落失败收敛（他方已处理时 finalize 会零行返回）
	}
	// 释放归属：死副本名下的 running 会话按 owner 条件只归那个 instance_id 认领
	// （ClaimPendingSessions：owner='' OR owner=自己）——不清 owner，副本切换后的续跑
	// 会永远没人认领（比对：finalize 的 continued 路径发生在同副本内，无需清）。
	if err := db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sess.SessionID).Update("owner", "").Error; err != nil {
		_, _ = repo.UpdateSessionStatus(ctx, db, sess.SessionID, model.SessionCreated, sess.Status)
		r.c.LogWarn("续跑释放归属失败 session=%s: %v（回落失败收敛）", sess.SessionID, err)
		return false
	}
	if err := repo.AddSessionAutoContinues(ctx, db, sess.SessionID, 1); err != nil {
		// 计数失败只留痕：下一拍预算判据仍按旧计数（最多多重试一轮，不会无限）。
		r.c.LogWarn("续跑计数失败 session=%s: %v", sess.SessionID, err)
	}
	// 保留用户已排队的输入（不结算）——它们是下一轮 prompt 的组成；再补一条续跑说明。
	if err := repo.AdmitSessionInput(ctx, db, &model.SessionInput{
		SessionID: sess.SessionID,
		Content: "（系统）上一轮运行因进程中断而中止（" + cause + "）。请基于对话历史中已完成的" +
			"步骤继续本轮任务；若某次工具调用结果未知，先按已有结论对账，不要盲目重复执行。",
	}); err != nil {
		// 输入没写进去 ⇒ created 无输入永远不会被认领：回滚状态并回落失败收敛。
		_, _ = repo.UpdateSessionStatus(ctx, db, sess.SessionID, model.SessionCreated, model.SessionRunning)
		r.c.LogWarn("续跑输入写入失败 session=%s: %v（回落失败收敛）", sess.SessionID, err)
		return false
	}
	// 悬挂环节按失败收账（本环节不跨轮重放，但会话本身在续跑）：措辞必须与
	// 「会话已按失败收敛」区分——2026-12-04 43 实弹里续跑成功后环节行仍写着
	// 「会话已按失败收敛」，时间线与会话终态自相矛盾。
	r.settleOrphanRunningSteps(ctx, sess, orphanStepSettledResumedNote)
	// 事件走构造器（event-check 门禁：裸载荷字面量只准在 events 包）。
	r.c.Publisher().PubEvent(sess.SessionID, sess.CaseID, nil, events.TurnEndedResumed(by, cause))
	r.c.Logf("中断自动续跑 session=%s by=%s（running→created，已注入续跑说明）", sess.SessionID, by)
	return true
}

// resumeApproved 已批准未核销审批单的重入：条件迁移认领 → 审批环节补账 → 执行尾段 → 收敛。
func (r *Recovery) resumeApproved(ctx context.Context, db *gorm.DB, sess *model.Session, a *model.Approval) {
	ok, err := repo.UpdateSessionStatus(ctx, db, sess.SessionID, model.SessionWaitingApproval, model.SessionRunning)
	if err != nil || !ok { // 他方已处理（多副本/重入竞争）
		return
	}
	// 协作式取消句柄（与 HandleTask 认领成功后注册同一语义）：恢复重入的执行段此前
	// 不注册——用户对此类会话调 Cancel 会得到「不在本副本执行」的误报，且已批准的
	// 执行段无法协作中止。基座同款排水脱钩（批次二百九十四）。
	ctx, cancel := context.WithCancelCause(contract.DetachTurnCtx(ctx, r.c.Deps().DrainTimeout))
	defer cancel(nil)
	defer r.TrackCancel(sess.SessionID, cancel)()
	// 审批环节行补账（审计连续）：环节迁移 + 补发 decided 事件。
	_, _ = repo.TransitionStep(ctx, db, a.StepID, contract.StepWaitingApproval, contract.StepApproved)
	r.c.Publisher().StepFinished(sess.SessionID, sess.CaseID, a.StepID, agents.ChangeControlSlug, contract.StepApproved)
	r.c.Publisher().Pub(sess.SessionID, sess.CaseID, &a.StepID, eventbus.EventApprovalDecided, "info",
		map[string]any{"approval_id": a.ApprovalID, "status": model.ApprovalApproved, "by": "recovery"})

	var plan protocol.Report
	if err := json.Unmarshal(a.PlanReport, &plan); err != nil {
		r.finishSessionFailed(ctx, sess, ekiterrors.Wrap(err, "恢复失败：方案快照解析"))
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
		r.finishRecoveredSession(db, sess, r.c.Planner().FinalizePlanOnly(&plan))
		return
	}
	status, token, _, err := r.c.Deps().Gate.AwaitDecision(ctx, a.ApprovalID) // approved → 立即返回推导 token
	if err != nil || status != model.ApprovalApproved {
		r.finishSessionFailed(ctx, sess, ekiterrors.Newf("恢复失败：审批凭据不可用（status=%s err=%v）", status, err))
		return
	}
	final, xerr := r.c.Planner().ExecuteAndVerify(ctx, sess, planStepID, a.ApprovalID, &plan, token)
	if xerr != nil {
		switch {
		case context.Cause(ctx) == contract.ErrUserCancelled:
			// 用户在恢复执行段中取消：落 cancelled 终态（detached——编排 ctx 已取消）。
			r.c.Finalizer().FinalizeCancelled(db, sess, map[string]any{"error": xerr.Error()})
		case context.Cause(ctx) == contract.ErrSteered:
			// 运行中接管：环节摘要作本轮报告、回 created 让 contract.Dispatcher 以接管消息开新一轮。
			dctx, dcancel := contract.DetachedCtx()
			defer dcancel()
			_, _ = r.c.Finalizer().FinalizeSteered(dctx, db, sess)
		case ctx.Err() != nil:
			// 进程停机：不落终态——running 留给 RecoverInterrupted 按事件静默收敛。
		default:
			r.finishSessionFailed(ctx, sess, xerr)
		}
		return
	}
	// 收尾写走 detached：终态写与取消落地之间的窗口内 ctx 取消会让 GORM 中止查询，
	// 会话滞留 running 被恢复循环误判 failed（与 HandleTask 成功收尾段同防护）。
	r.finishRecoveredSession(db, sess, final)
}

// finishRecoveredSession 恢复重入的成功收尾（detached 写终态，防取消窗口；plan 模式
// 恢复分支与执行恢复段共用）。
func (r *Recovery) finishRecoveredSession(db *gorm.DB, sess *model.Session, final *protocol.Report) {
	dctx, dcancel := contract.DetachedCtx()
	defer dcancel()
	// 协议投影同正常成功收尾契约（批次一百四十一缺陷修正）：恢复轮此前只写 Markdown，
	// 机器面（final_report_json）在恢复路径丢失。
	finalMD := protocol.Render(final)
	finalJSON := ""
	if raw, merr := json.Marshal(final); merr == nil {
		finalJSON = string(raw)
	} else {
		r.c.Logf("session=%s 恢复收尾协议 JSON 序列化失败（本轮回退纯 Markdown）: %v", sess.SessionID, merr)
	}
	if _, ferr := repo.FinalizeSession(dctx, db, sess.SessionID, model.SessionRunning, model.SessionSucceeded, finalMD, &finalJSON); ferr != nil {
		r.c.Logf("恢复收尾终态落库失败 session=%s: %v", sess.SessionID, ferr)
	}
	// 轮括号收口（批次二百八十四）：恢复重入的成功收尾同样关闭原 HandleTask 认领的开放轮。
	r.c.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventTurnEnded, "info",
		map[string]any{"status": model.SessionSucceeded, "closed_by": "recovery"})
	r.c.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "info", map[string]any{"status": model.SessionSucceeded})
}

// finishSessionFailed 恢复路径的失败收敛（与 HandleTask 错误尾段同语义；报告+状态单事务）。
// 同步结算悬挂的 running 环节行——恢复收敛只落会话终态会让环节行永久滞留 running，
// 时间线出现永不停止的「卡顿条」（生产真机「终态语义不一致」实相，2026-09-21 收口）。
func (r *Recovery) finishSessionFailed(ctx context.Context, sess *model.Session, err error) {
	// 终态写判错（此前丢弃返回值）：写失败 ⇒ 会话仍滞留 running，恢复循环下轮再收敛
	// （自愈路径存在，但静默会让「恢复循环停摆」与「写面抖动」不可分辨）。
	if _, ferr := repo.FinalizeSession(ctx, r.c.Deps().DB, sess.SessionID, model.SessionRunning, model.SessionFailed, "## 会话失败\n\n"+err.Error(), nil); ferr != nil {
		r.c.Logf("恢复收敛终态落库失败 session=%s: %v（会话仍滞留 running，恢复循环下轮再收敛）", sess.SessionID, ferr)
	}
	r.settleOrphanRunningSteps(ctx, sess, orphanStepSettledFailedNote)
	// 轮括号收口（批次二百八十四）：审批恢复路径的失败收敛同样关闭开放轮。
	r.c.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventTurnEnded, "error",
		map[string]any{"status": model.SessionFailed, "closed_by": "recovery", "error": err.Error()})
	r.c.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "error", map[string]any{"error": err.Error()})
}

// 悬挂环节收账文案（按会话去向二选一，见 settleOrphanRunningSteps）。
const (
	// orphanStepSettledFailedNote 会话本身 failed 收敛（finalize/审批恢复失败路径）。
	orphanStepSettledFailedNote = "编排中断恢复：会话已按失败收敛：未竟环节随会话终态收 failed"
	// orphanStepSettledResumedNote 会话被轮级续跑接管（状态回 created，本轮不再续跑
	// 该环节；旧环节的未收口调用由账本/副作用闸对账）。
	orphanStepSettledResumedNote = "编排中断恢复（轮级续跑）：本环节不跨轮重放，按失败收账；续跑轮重新规划"
)

// settleOrphanRunningSteps 会话收敛后把仍处 running 的环节行批量收 failed
// （事件静默/进程死亡时环节迁移没跑完的残留）。
//
// note 是环节错误文案：调用方按**会话实际去向**选——失败收敛与轮级续跑的措辞不同
// （续跑会话说「会话已按失败收敛」会让时间线与终态自相矛盾）。
func (r *Recovery) settleOrphanRunningSteps(ctx context.Context, sess *model.Session, note string) {
	if note == "" {
		note = orphanStepSettledFailedNote
	}
	// 口径与终态面同款（批次五百四十五）：created + running 两类残留都收（启动迁移
	// 丢了留下 created 行、收口迁移丢了留下 running 行）。
	n, err := repo.SettleOrphanSteps(ctx, r.c.Deps().DB, sess.SessionID, note)
	if err != nil {
		r.c.Logf("恢复收敛结算悬挂环节失败 session=%s: %v", sess.SessionID, err)
		metrics.ObserveSessionOrphanStepsSettleFailed()
		return
	}
	if n > 0 {
		r.c.Logf("恢复收敛结算悬挂环节 session=%s 收敛 %d 行", sess.SessionID, n)
		metrics.ObserveSessionOrphanStepsSettled(model.SessionFailed, n)
	}
}

// trackCancel 注册协作式取消句柄并返回注销 cleanup（defer trackCancel(id, cancel)()）。
// HandleTask 与 resumeApproved 双消费点共用——注册/注销必须成对且仅在认领成功后注册
// （败者的无条件 delete 曾把胜者句柄删掉，会话对 Cancel API 不可见）。
func (r *Recovery) TrackCancel(sessionID string, cancel context.CancelCauseFunc) func() {
	r.mu.Lock()
	if r.cancels == nil {
		r.cancels = make(map[string]context.CancelCauseFunc) // 零值 Scheduler 首用惰性建表
	}
	r.cancels[sessionID] = cancel
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		delete(r.cancels, sessionID)
		r.mu.Unlock()
	}
}

// activeTurns 在途轮计数（取消注册表非空=有轮在跑）。轮注册表是**宿主状态**
// （谁在跑轮、轮怎么认领），不属于 agent-harness 内核机制，故留在本侧。
func (r *Recovery) ActiveTurns() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.cancels)
}

// cancelAllTurns 强制取消全部在途轮（排水超时收刀用；快照后逐个调用，避免持锁调
// 回调——cancelCauseFunc 内部会触发收尾路径，持锁重入即死锁）。
func (r *Recovery) CancelAllTurns(cause error) {
	r.mu.Lock()
	fns := make([]context.CancelCauseFunc, 0, len(r.cancels))
	for _, c := range r.cancels {
		fns = append(fns, c)
	}
	r.mu.Unlock()
	for _, c := range fns {
		c(cause)
	}
}

// ── 宿主对外面：公开 API 留在宿主签名，实现已下沉本结构 ──────────────────

// Turns 排水收刀计数面（drain.Turns 的最小实现：计数 + 批量取消）。
//
// 为什么在本包：计数与批量取消的实现已随取消注册表下沉到恢复面（该表与其锁同
// 生命周期）——把计数面留在宿主等于让宿主持有簇的内部状态。
type Turns struct{ R *Recovery }

// Active 在途轮数。
func (t Turns) Active() int { return t.R.ActiveTurns() }

// CancelAll 取消全部在途轮（cause 随生命周期传播）。
func (t Turns) CancelAll(cause error) { t.R.CancelAllTurns(cause) }
