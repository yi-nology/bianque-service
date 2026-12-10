package automation

// 自动化调度桥（spec 2026-09-11-automation §4）：ekit timertask 双后端上的链式续约。
//
// 每条 active 规则在队列里恒有一条「下一次触发」预约（Task{ID: auto:<id>:<fire_ts>}）：
// 到点 HandleFire 执行后计算再下一拍并再预约——生命周期变更（停用/删除/完结/改期）的
// 语义收敛为「到点校验后不再续约」，因为 ekit TimerTask 没有 Remove API（spec §4.2）。
//
// 幂等双保险（spec §4.4，本需求最高风险点）：
//  1. 任务 ID 含 fire_ts 且 Send 显式固定 CreateTime=EndTime——timertask#75 修后
//     （redis v0.2.9）库内已把 member 规范化为 CreateTime=EndTime 的拷贝，「同拍重发
//     = 同 member」成为库内不变量；本调用点仍显式钉值（数值不变，语义从「调用方
//     纪律」退役为「与库内规范化同形的显式声明」，上游再回归时此处仍是一道防线）；
//  2. run 表 (automation_id, fire_ts) 唯一约束裁定唯一 winner，兜住后端幂等被绕过的
//     一切路径（含定时任务 × 扫描兜底 × 多副本并发）。

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/oagentkit/textx/textutil"
	"github.com/oekit/pkg/stringx"
	"github.com/oekit/timertask"

	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

// fireTaskAction 到点任务动作名（Handler 按此分发；预留未来动作类型）。
const fireTaskAction = "automation.fire"

// ErrAnchorDrifted 到点续约时锚点已不归本拍（校验与落库之间规则被改期，check-then-act
// 窗口由 AdvanceAutomationNext/CompleteAutomationIfAnchor 的条件谓词闭合）：本拍放弃
// 续约，新锚点的拍由改期排程接管。advanceAfter 捕获后降为 warn 不重试（扫描兜底对
// 新锚点照常工作，重试旧拍只会反复空转）。
var ErrAnchorDrifted = errors.New("自动化锚点已漂移（改期生效），本拍不再续约")

// taskID 同一拍的任务唯一 ID：预约/重挂/多副本重复 Send 产出字节级一致的任务。
func taskID(automationID string, fireTS int64) string {
	return fmt.Sprintf("auto:%s:%d", automationID, fireTS)
}

// newAutomationTraceID 生成拍级 32 位 hex trace（spec §6.4「32 位 trace=与日志一致」）：
// 与 HTTP 信封 trace 同构，排障时可直接在日志/会话/运行历史三面互查。
// 随机源失败属系统级异常：退化为时间戳派生的 32 位 hex（仍保证长度与唯一性量级），
// 不让 trace 生成失败掐死定时任务本身。
func newAutomationTraceID() string {
	tok, err := stringx.RandomTokenOrFallback(16, stringx.TokenHex,
		func() string { return fmt.Sprintf("%032x", time.Now().UnixNano()) })
	if err != nil {
		return fmt.Sprintf("%032x", time.Now().UnixNano())
	}
	return tok
}

// armTask 挂一条到点预约（后端未注入则跳过——扫描兜底仍会兜住到期拍）。
func (s *AutomationSvc) armTask(automationID string, fireAt time.Time) {
	if s.backend == nil || fireAt.IsZero() {
		return
	}
	fireTS := fireAt.Unix()
	task := &timertask.Task{
		ID:         taskID(automationID, fireTS),
		CreateTime: fireTS, // 固定为触发时刻：同拍任务 JSON 字节级一致，ZAdd member 天然幂等
		EndTime:    fireTS,
		Action:     fireTaskAction,
		Param:      automationID,
		Extra:      taskID(automationID, fireTS), // 死信/日志排查用（Task 无冗余列，借用 Extra）
	}
	if err := s.backend.Send(context.Background(), task); err != nil {
		s.errorf("自动化预约失败: id=%s fire=%d err=%v", automationID, fireTS, err)
	}
}

// nextFireUnified 权威下一拍(批608):schedule_rule 非空→rule.NextAfter(锚点/日历);
// 空=存量 cron-only 规则→nextFireCron(行为与批608 前逐字不变)。调度桥唯一取下一拍入口
// (链式续约/ArmAll/SweepDue 全走它)——scheduleRule 是权威,cron 只是兼容展示。
func nextFireUnified(a *model.Automation, from time.Time) (time.Time, error) {
	if a.ScheduleRule != "" {
		rule, err := ParseScheduleRule(a.ScheduleRule)
		if err != nil {
			return time.Time{}, ekiterrors.Wrap(err, "schedule_rule 解析失败")
		}
		return rule.NextAfter(from)
	}
	return nextFireCron(a.CronExpr, from)
}

// scheduleNext 排期推进。hasFired=false（Create/ArmAll 的首次预约）：
// cron 从当前时间起算、run_at 用其自带时刻，落库锚点并挂任务；
// hasFired=true（拍后推进）：run_at 已兑现即完结，cron 按错拍向前锚定算下一拍，
// max_runs 达标（run_count 以刚落账的行内值为准）收敛 completed 不再续约。
func (s *AutomationSvc) scheduleNext(ctx context.Context, a *model.Automation, firedAnchor time.Time, hasFired bool) error {
	if hasFired {
		// 到点分支的推进/完结必须持有锚点（expect=fire_ts）：校验与落库之间规则被改期
		// 时旧拍在此死亡，不覆盖新锚点（check-then-act 窗口闭合，见 AdvanceAutomationNext）。
		if a.TriggerType == "run_at" {
			if ok, err := repo.CompleteAutomationIfAnchor(ctx, s.db, a.ID, firedAnchor); err != nil {
				return err
			} else if !ok {
				return ErrAnchorDrifted
			}
			return nil
		}
		if a.MaxRuns > 0 && a.RunCount >= a.MaxRuns {
			if ok, err := repo.CompleteAutomationIfAnchor(ctx, s.db, a.ID, firedAnchor); err != nil {
				return err
			} else if !ok {
				return ErrAnchorDrifted
			}
			return nil
		}
	}
	if a.TriggerType != "cron" && !hasFired {
		if a.RunAt == nil {
			return ekiterrors.Newf("run_at 规则缺时刻: %s", a.ID)
		}
		if err := repo.SetAutomationNext(ctx, s.db, a.ID, *a.RunAt); err != nil {
			return err
		}
		s.armTask(a.ID, *a.RunAt)
		return nil
	}
	next, err := nextFireUnified(a, firedAnchor)
	if err != nil {
		return err
	}
	if hasFired {
		if ok, err := repo.AdvanceAutomationNext(ctx, s.db, a.ID, firedAnchor, next); err != nil {
			return err
		} else if !ok {
			return ErrAnchorDrifted
		}
	} else if err := repo.SetAutomationNext(ctx, s.db, a.ID, next); err != nil {
		return err
	}
	s.armTask(a.ID, next)
	return nil
}

// ArmAll boot re-arm：为全部启用中规则补挂预约。standalone 的 LocalBackend 任务在内存
// （重启即丢）必须重建；Redis 后端场景下同拍任务幂等，多副本并发 re-arm 无害（spec §4.3）。
// cron 锚点已过期（停机跨拍）的规则**跳过重算**：scheduleNext(false) 会把锚点无条件推到
// 未来拍，SweepDue 恒看不到过期锚点 → 跨拍静默丢失（实弹审计发现）；保留过期锚点交给
// SweepDue → HandleFire → 实拍后 CAS 推进，与 run_at 的补跑语义对齐。
func (s *AutomationSvc) ArmAll(ctx context.Context) error {
	list, err := repo.ListActiveAutomations(ctx, s.db)
	if err != nil {
		return err
	}
	now := time.Now()
	skippedStale := 0
	for i := range list {
		a := &list[i]
		if a.TriggerType == "cron" && a.NextRunAt != nil && a.NextRunAt.Before(now) {
			skippedStale++
			continue // 停机跨拍：交 SweepDue 补跑
		}
		if err := s.scheduleNext(ctx, a, now, false); err != nil {
			s.errorf("自动化 re-arm 失败: id=%s err=%v", a.ID, err)
		}
	}
	if len(list) > 0 {
		s.warnf("自动化 re-arm: %d 条启用中规则（停机跨拍待补跑 %d 条）", len(list), skippedStale)
	}
	return nil
}

// Run 阻塞消费循环（app.GoBackground 调用）：re-arm 后交给后端 Start（ctx 取消退出）。
func (s *AutomationSvc) Run(ctx context.Context) error {
	if s.backend == nil {
		return nil
	}
	if err := s.ArmAll(ctx); err != nil {
		s.errorf("自动化 boot re-arm 失败（扫描兜底将持续补挂）: %v", err)
	}
	return s.backend.Start(ctx)
}

// SweepDue 到期扫描兜底（app.GoBackground 周期调用）：补住「预约任务丢失」的一切窗口
// （crash 在建会话成功与续约之间、停机跨拍后的 re-arm 空隙、后端 Send 失败等）。
// 幂等性由 run 唯一约束保证——与定时任务/其他副本并发触发同一拍时只有一方生效。
func (s *AutomationSvc) SweepDue(ctx context.Context) {
	due, err := repo.ListDueAutomations(ctx, s.db, time.Now())
	if err != nil {
		s.errorf("自动化到期扫描失败: %v", err)
		return
	}
	for i := range due {
		a := &due[i]
		fireTS := a.NextRunAt.Unix()
		if err := s.HandleFire(ctx, &timertask.Task{
			ID: taskID(a.ID, fireTS), EndTime: fireTS, Action: fireTaskAction, Param: a.ID,
		}); err != nil {
			s.errorf("自动化扫描触发失败: id=%s err=%v", a.ID, err)
		}
	}
	if s.backend != nil {
		if n, err := s.backend.PendingCount(ctx); err == nil {
			metrics.SetAutomationQueue(n)
		}
	}
}

// HandleFire 到点处理（timertask Handler + 扫描兜底共用入口）。返回 error 交给
// timertask 重试（建会话瞬时失败场景）；规则缺失/停用/完结/重放吞没一律 return nil 丢弃。
func (s *AutomationSvc) HandleFire(ctx context.Context, t *timertask.Task) error {
	a, err := repo.GetAutomation(ctx, s.db, t.Param)
	if err != nil {
		s.warnf("自动化拍丢弃（规则不存在，疑似已删除的残留预约）: %v", err)
		return nil // 自愈：不续约
	}
	if !a.Enabled || a.Status != "active" {
		s.warnf("自动化拍丢弃（已停用或已完结）: id=%s fire=%d", a.ID, t.EndTime)
		return nil // 自愈：不续约
	}
	// 锚点校验：只有当前锚点拍可执行。改期/推进后仍在途的旧任务在此死亡——
	// 不校验会双链并行（改期前后的两个锚点各自续约成环，parallel 下拍频翻倍），
	// 且同规则两拍并发会双双通过重叠检查（拍级 TOCTOU）。锚点唯一即可拍，
	// 与 run 唯一约束、接管时限共同构成三重防线（spec §4.4/§4.5）。
	if a.NextRunAt == nil || a.NextRunAt.Unix() != t.EndTime {
		s.warnf("自动化拍丢弃（锚点已漂移）: id=%s fire=%d next=%v",
			a.ID, t.EndTime, a.NextRunAt)
		return nil // 自愈：不续约
	}
	fireAt := time.Unix(t.EndTime, 0)

	// 唯一约束裁定 winner：定时任务/扫描兜底/多副本并发只有一方登记成功。
	// 落败方按已登记行的状态分流（见 takeoverRun）。
	// trace 在登记前生成：失败拍也能按 trace 对账（run 行与日志同 ID）。
	run := &model.AutomationRun{
		AutomationID: a.ID, FireTS: t.EndTime, Status: model.AutomationRunPending,
		TraceID: newAutomationTraceID(),
	}
	created, err := repo.CreateAutomationRun(ctx, s.db, run)
	if err != nil {
		return err // 交给 timertask 重试
	}
	if !created {
		cur, ok, err := s.takeoverRun(ctx, a.ID, t.EndTime)
		if err != nil {
			return err
		}
		if !ok {
			// 吞没分两种：winner 存活窗口内的正常重复投递（run_pending 未超时）——winner
			// 负责后续；以及「winner 已完成本拍但续约失败」的自锁残留——锚点仍指本拍
			//（若 winner 续约成功，锚点已前移，上方锚点校验早就丢弃本拍，不会走到这里）。
			// 后者若也吞没，锚点永远无人推进：SweepDue 每拍扫到、每拍撞唯一键、每拍吞没，
			// 规则静默停摆到重启。终态行且锚点未动 → 本方补偿续约。
			if cur != nil && (cur.Status == model.AutomationRunCreated || cur.Status == model.AutomationRunSkippedOverlap) {
				s.warnf("自动化续约补偿：本拍已执行但锚点未推进，补续约: id=%s fire=%d", a.ID, t.EndTime)
				// 补偿缺账（实弹审计）：winner 崩在 bump 之前时 run_count/last_session_id
				// 永久缺账，max_runs 有界规则可越界多跑一拍——按 last_session_id 判重补账。
				if cur.SessionID != "" && a.LastSessionID != cur.SessionID {
					_ = repo.BumpAutomationFired(ctx, s.db, a.ID, cur.SessionID, time.Now())
				}
				return s.advanceAfter(ctx, a, fireAt)
			}
			return nil
		}
		run = cur
		// 接管方先认领孤儿会话（M6）：winner 可能「建会话成功、回写 created 前崩溃」，
		// 直接重跑会双建会话。按 creator=automation:<id> + created_at≥run.CreatedAt
		// 认出本拍会话（两时间戳同由 winner 时钟写入，跨副本偏差不影响比较），
		// 认领并补账，不新建。
		if run.Status == model.AutomationRunPending { // 仅超窗接管会走到这里（窗内已吞没）
			if orphan, oerr := repo.LatestSessionByCreatorSince(ctx, s.db,
				model.CreatorAutomation+a.ID, run.CreatedAt); oerr != nil {
				s.warnf("自动化接管认领查询失败（按未建会话处理）: id=%s fire=%d err=%v", a.ID, t.EndTime, oerr)
			} else if orphan != nil && orphan.SessionID != "" {
				s.warnf("自动化接管认领孤儿会话（防双建): id=%s fire=%d session=%s trace=%s",
					a.ID, t.EndTime, orphan.SessionID, run.TraceID)
				if err := repo.UpdateAutomationRun(ctx, s.db, run.ID, model.AutomationRunCreated, orphan.SessionID, ""); err != nil {
					return err
				}
				if run.TraceID != "" && orphan.TraceID == "" {
					_ = repo.SetSessionTraceID(ctx, s.db, orphan.SessionID, run.TraceID)
				}
				if a.LastSessionID != orphan.SessionID {
					_ = repo.BumpAutomationFired(ctx, s.db, a.ID, orphan.SessionID, time.Now())
				}
				s.emitAudit(ctx, eventbus.EventAutomationFired, a, map[string]any{
					"session_id": orphan.SessionID, "fire_ts": t.EndTime,
					"trace_id": run.TraceID, "adopted": true,
				})
				_ = repo.PruneAutomationRuns(ctx, s.db, a.ID, model.AutomationRunHistoryKeep)
				return s.advanceAfter(ctx, a, fireAt)
			}
		}
	}

	// 重叠检查（skip 策略）：上一拍会话未终态则本拍跳过（防巡检堆积），锚点照常推进
	if a.OverlapPolicy != "parallel" {
		live, err := repo.HasLiveRunForAutomation(ctx, s.db, a.ID)
		if err != nil {
			return err
		}
		if live {
			if err := repo.UpdateAutomationRun(ctx, s.db, run.ID, model.AutomationRunSkippedOverlap, "", "上一拍会话尚未结束"); err != nil {
				return err
			}
			s.warnf("自动化拍跳过（重叠）: id=%s fire=%d trace=%s", a.ID, t.EndTime, run.TraceID)
			metrics.ObserveAutomation("skipped_overlap")
			_ = repo.PruneAutomationRuns(ctx, s.db, a.ID, model.AutomationRunHistoryKeep)
			return s.advanceAfter(ctx, a, fireAt)
		}
	}

	sess, err := s.fireAndSettle(ctx, a, run)
	if err != nil {
		metrics.ObserveAutomation("failed")
		return err // 重试耗尽 → ekit OnFailure → 死信 + notifier
	}
	if err := repo.BumpAutomationFired(ctx, s.db, a.ID, sess.SessionID, time.Now()); err != nil {
		return err
	}
	s.emitAudit(ctx, eventbus.EventAutomationFired, a, map[string]any{
		"session_id": sess.SessionID, "fire_ts": t.EndTime, "trace_id": run.TraceID,
	})
	metrics.ObserveAutomation("created")
	return s.advanceAfter(ctx, a, fireAt)
}

// runPendingTakeoverAfter run_pending 行的接管时限：超过即认定 winner 已死（crash 残留），
// 本方接管重试建会话。时限须覆盖 timertask 重试延迟（3×5s）内 winner 正常完成的场景，
// 否则重投递会与存活 winner 双建会话。
const runPendingTakeoverAfter = 20 * time.Second

// takeoverRun 落败方分流：仅可接管「失败待重试」与「crash 残留」的行；已终态（created/
// skipped_overlap）或仍在存活窗口内的 run_pending 属正常重复投递，吞没（不建会话不续约——
// winner 负责续约）。返回 ok=false 表示直接吞没；终态吞没时带回 cur 行，由调用方
// 判定是否属「续约失败自锁」走补偿续约（HandleFire）。
func (s *AutomationSvc) takeoverRun(ctx context.Context, automationID string, fireTS int64) (*model.AutomationRun, bool, error) {
	cur, err := repo.GetAutomationRun(ctx, s.db, automationID, fireTS)
	if err != nil || cur == nil {
		return nil, false, err // 行消失（理论不可达）：吞没
	}
	switch cur.Status {
	case model.AutomationRunFailedEnqueue:
		return cur, true, nil // 上次建会话失败已落账，timertask 重投递 → 重试
	case model.AutomationRunPending:
		if time.Since(cur.CreatedAt) < runPendingTakeoverAfter {
			return nil, false, nil // winner 大概率仍在处理：吞没
		}
		return cur, true, nil // crash 残留：接管
	default:
		return cur, false, nil // 已终态：重复投递，吞没（自锁判定在 HandleFire）
	}
}

// advanceAfter 实跑/跳过后推进锚点（run_count 已落账，重读取最新值判完结）。
func (s *AutomationSvc) advanceAfter(ctx context.Context, a *model.Automation, firedAnchor time.Time) error {
	fresh, err := repo.GetAutomation(ctx, s.db, a.ID)
	if err != nil {
		return err // 规则恰被删除：无锚点可推进，预约也不应续——直接返回
	}
	if err := s.scheduleNext(ctx, fresh, firedAnchor, true); err != nil {
		if errors.Is(err, ErrAnchorDrifted) {
			// 锚点已归新排期：本拍放弃续约（重试旧拍只会反复空转，扫描兜底对新锚点照常）。
			s.warnf("自动化锚点已漂移（改期生效），本拍不再续约: id=%s fire=%v", a.ID, firedAnchor)
			return nil
		}
		s.errorf("自动化续约失败（扫描兜底将重试）: id=%s err=%v", a.ID, err)
	}
	return nil
}

// fireAndSettle 建「拍会话」并回填 run 状态（HandleFire 定时拍与 TriggerNow 手动拍共用，
// 批次二十九收敛）：建会话失败落 failed_enqueue 账后原样上交（定时拍交 timertask 重试，
// 手动拍报给操作者）；成功回填 created——回填失败一并上交，不再静默（run 行停在
// run_pending 会让重投递的接管判定与运行历史失据）。错误截断统一 textutil.TruncEllipsis。
//
// scopeUsers 附加的可用面判定身份（手动拍传操作者；定时拍为空——规则作者在
// fireSession 内恒判）。批 680：团队规则被他人手动触发时，触发者的天花板同样生效。
func (s *AutomationSvc) fireAndSettle(ctx context.Context, a *model.Automation, run *model.AutomationRun, scopeUsers ...string) (*model.Session, error) {
	sess, err := s.fireSession(ctx, a, scopeUsers...)
	if err != nil {
		// 失败拍的 trace 已在 run 插入时落库（对账不丢）；错误原因一并留痕。
		_ = repo.UpdateAutomationRun(ctx, s.db, run.ID, model.AutomationRunFailedEnqueue, "", textutil.TruncEllipsis(err.Error(), 500))
		return nil, err
	}
	// trace 贯穿（M6）：同值回写会话——「运行历史 → 会话 → 日志」一条链可复制排障。
	// 回写失败只告警不掐拍：会话已建成功，丢 trace 是排障信息降级，不是执行失败。
	if run.TraceID != "" {
		if terr := repo.SetSessionTraceID(ctx, s.db, sess.SessionID, run.TraceID); terr != nil {
			s.warnf("自动化 trace 回写会话失败: id=%s session=%s err=%v", a.ID, sess.SessionID, terr)
		} else {
			sess.TraceID = run.TraceID
		}
	}
	if err := repo.UpdateAutomationRun(ctx, s.db, run.ID, model.AutomationRunCreated, sess.SessionID, ""); err != nil {
		return nil, err
	}
	// 运行历史滚动窗口（M6，200 条口径）：成功拍后剪旧——只在本规则范围内，幂等。
	_ = repo.PruneAutomationRuns(ctx, s.db, a.ID, model.AutomationRunHistoryKeep)
	return sess, nil
}

// fireSession 到点创建会话（缝：生产=SessionSvc.Create，全链继承）。绑定专家在触发时
// 已不可用（全局停用/卸载/本人可用面关闭）→ 降级自动路由（slug 置空），不 fail 整拍
// ——排期任务韧性优先，与粘性路径的停用降级同语义（会话层由锚点直派前查 Plugboard 兜底）。
func (s *AutomationSvc) fireSession(ctx context.Context, a *model.Automation, scopeUsers ...string) (*model.Session, error) {
	slug := strings.TrimSpace(a.ExpertSlug)
	if slug != "" && s.validateExpert(slug) != nil {
		s.warnf("自动化 %s 绑定专家 %s 不可用，本次触发降级自动路由", a.ID, slug)
		slug = ""
	}
	// 本人可用面（批 680）：规则作者恒判；手动触发追加操作者——任一被禁用即降级。
	// 只看全局插拔会漏掉「先建规则、后设天花板」与团队规则被他人触发两条时序。
	if slug != "" && s.assetScope != nil {
		for _, username := range append([]string{a.CreatedBy}, scopeUsers...) {
			if strings.TrimSpace(username) == "" {
				continue
			}
			sc, err := s.assetScope(ctx, username)
			if err != nil || sc == nil {
				continue // fail-open：偏好存储抖动不掐死定时任务
			}
			if sc.Disabled(slug) { // 专家 ∪ 链（批 680：包禁用派生的链同样不可执行）
				s.warnf("自动化 %s 绑定目标 %s 已被 %s 的可用面关闭，本次触发降级自动路由", a.ID, slug, username)
				slug = ""
				break
			}
		}
	}
	// 到点会话继承规则的执行策略模式（spec 2026-09-14-policy-modes-audit-gate-design §7）：
	// auto/full 的无人值守代批语义与会话链完全同一，自动化不提供任何绕过。
	// creator=automation:<id>：自动化身份进提审分离链路（分离开启时代批走 system_policy
	// 不受影响，人工 approve 与提审身份天然不同）。
	sess, err := s.sessionCreator(ctx, a.Entry, a.Input, a.Host, a.Cluster, slug, a.PolicyMode, model.CreatorAutomation+a.ID) // cluster=K8s 集群目标（二态互斥，normalizeSpec 已清 host）
	if err != nil {
		return nil, err
	}
	// 产出会话随入口落团（批次一百零六入口平面团队化延伸）：规则挂了团队即 stamp——
	// best-effort，会话已建成功，stamp 失败不炸本轮触发。
	if a.TeamID != "" {
		if terr := repo.SetSessionTeamID(ctx, s.db, sess.SessionID, a.TeamID); terr != nil {
			s.warnf("自动化 %s 产出会话 %s 落团队 %s 失败: %v", a.ID, sess.SessionID, a.TeamID, terr)
		}
	}
	return sess, nil
}
