package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/ekit/data/timertask"
	"git.enjoye.top/enjoydream/ekit/pkg/errors"
	"git.enjoye.top/enjoydream/ekit/pkg/timex/cron"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/agentkit/textutil"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/policy"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/engine/statemachine"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// AutomationSvc 定时自动化（spec 2026-09-11-automation）：规则 CRUD + 到点创建会话。
// 到点动作复用 SessionSvc.Create 全链（编排/审批/报告/凭证归因），自动化不提供任何绕过
// 审批的通道；调度面见 automation_runner.go（ekit timertask 链式续约 + 到期扫描兜底）。
type AutomationSvc struct {
	db       *gorm.DB
	bus      *eventbus.Bus
	sessions *SessionSvc
	notifier *Notifier
	log      scheduler.Logger

	// sessionCreator 会话创建缝（生产=SessionSvc.Create；测试注入假实现断言触发参数）。
	// creator 参数：自动化触发会话的身份标识（"automation:<id>"，提审分离链路起点）。
	sessionCreator func(ctx context.Context, entry, input, host, cluster, expertSlug, policyMode, creator string) (*model.Session, error)
	// validateExpert 绑定执行专家校验缝（生产=SessionSvc.ValidateExpertSlug；测试注入假校验）。
	validateExpert func(string) error
	// backend 定时任务后端（装配方注入：standalone=Local / cluster=Redis；nil=仅扫描兜底兜住到期拍）。
	backend automationQueue
	// maxTotal 规则总数配额（conf automation.max_total；缺省 200）。
	maxTotal int
	// outcomeHook FR-12 终态推送缝（生产=notifier.AutomationOutcome；测试=记录器）。
	outcomeHook func(a *model.Automation, sessionID, status, reason string, needsReview bool)
	// manualOutcome 手工会话终态报告卡缝（闭环第一公里，2026-09-19）：反查不到 automation
	// 的会话此前终态完全静默——值班把问题丢进来，结论只躺在控制台。nil=不推。
	manualOutcome func(sessionID, title, entry, status, reason string, needsReview bool)
}

// automationQueue 定时任务后端最小面（=ekit timertask.TimerTask；测试可替身）。
type automationQueue interface {
	Send(ctx context.Context, task *timertask.Task) error
	Start(ctx context.Context) error
	PendingCount(ctx context.Context) (int64, error)
}

// NewAutomationSvc 构造（调度后端经 SetBackend 注入；notifier/log 可缺省）。
func NewAutomationSvc(db *gorm.DB, bus *eventbus.Bus, sessions *SessionSvc, notifier *Notifier) *AutomationSvc {
	s := &AutomationSvc{
		db:       db,
		bus:      bus,
		sessions: sessions,
		notifier: notifier,
		sessionCreator: func(ctx context.Context, entry, input, host, cluster, expertSlug, policyMode, creator string) (*model.Session, error) {
			return sessions.Create(ctx, entry, input, host, cluster, expertSlug, policyMode, creator, Viewer{})
		},
		validateExpert: func(slug string) error {
			if sessions == nil {
				return errors.NewBadRequestError("会话服务未装配，不可绑定专家")
			}
			return sessions.ValidateExpertSlug(slug)
		},
	}
	return s
}

// SetValidateExpert 注入绑定专家校验缝（测试用）。
func (s *AutomationSvc) SetValidateExpert(fn func(string) error) { s.validateExpert = fn }

// SetBackend 注入定时任务后端（Run 阻塞消费；注入前创建的规则由 ArmAll/扫描兜底补挂）。
func (s *AutomationSvc) SetBackend(b automationQueue) { s.backend = b }

// SetLog 注入日志（可缺省：测试静默）。
func (s *AutomationSvc) SetLog(l scheduler.Logger) { s.log = l }

// SetMaxTotal 注入规则配额（0=缺省 200）。
func (s *AutomationSvc) SetMaxTotal(n int) {
	if n > 0 {
		s.maxTotal = n
	}
}

func (s *AutomationSvc) quota() int {
	if s.maxTotal > 0 {
		return s.maxTotal
	}
	return 200
}

func (s *AutomationSvc) warnf(format string, args ...any) {
	if s.log != nil {
		s.log.Warnf(format, args...)
	}
}

func (s *AutomationSvc) errorf(format string, args ...any) {
	if s.log != nil {
		s.log.Errorf(format, args...)
	}
}

// emitAudit 规则级留痕（bq_event + 总线；无会话归属，/audit?type=automation_ 前缀可见）。
// 委托 publishEvent 唯一出口——此前本处漏 logredact 脱敏、且用请求 ctx（请求取消连坐
// 丢审计），批次二十七 §3 收敛修复。
func (s *AutomationSvc) emitAudit(ctx context.Context, typ string, a *model.Automation, extra map[string]any) {
	payload := map[string]any{"id": a.ID, "title": a.Title, "trigger_type": a.TriggerType, "entry": a.Entry}
	for k, v := range extra {
		payload[k] = v
	}
	publishEvent(s.db, s.bus, "", "", nil, typ, "info", payload, func(err error) {
		s.warnf("自动化审计落库失败: type=%s id=%s err=%v", typ, a.ID, err)
	})
}

// ─── 校验与表达式 ───

// validateSpec 创建/更新共用校验（批次二十八：input/entry/host 规则改调会话侧
// validateSessionInput 真复用——到点即创建会话，同一约束同一文案；此前注释自称复用
// 实为复制且 entry 文案漏列 chain，与 validEntry 白名单不符）。
// cron 限 5 字段或 @ 简语：ekit Parse 兼容 6 字段（秒级），运维排期刻意不暴露。
func validateSpec(triggerType, cronExpr, runAt, entry, input, host, overlap string, maxRuns int) (*time.Time, error) {
	if entry == "" {
		entry = "patrol" // 自动化以巡检为主场景；显式入口见前端下拉
	}
	if err := validateSessionInput(entry, input, host); err != nil {
		return nil, err
	}
	switch overlap {
	case "", "skip":
	case "parallel":
	default:
		return nil, errors.NewBadRequestError(fmt.Sprintf("overlap 非法: %q（skip|parallel）", overlap))
	}
	if maxRuns < 0 {
		return nil, errors.NewBadRequestError("max_runs 不可为负（0=无限）")
	}
	var at *time.Time
	switch triggerType {
	case "cron":
		if err := validateCronExpr(cronExpr); err != nil {
			return nil, err
		}
	case "run_at":
		t, err := time.Parse(time.RFC3339, runAt)
		if err != nil {
			return nil, errors.NewBadRequestError("run_at 须为 RFC3339 时间（如 2026-09-12T09:00:00+08:00）: " + err.Error())
		}
		at = &t
	default:
		return nil, errors.NewBadRequestError(fmt.Sprintf("trigger_type 非法: %q（cron|run_at）", triggerType))
	}
	return at, nil
}

// validateCronExpr 表达式合法性：5 字段或 @ 简语/@every 时长；6 字段（秒级）拒绝。
// 除可解析外还须存在未来触发点（如 `0 0 30 2 *`——2 月 30 日永不存在，Parse 可过但
// Next 恒零值）：否则 Create 落库后永远算不出首拍锚点，规则静默休眠。
func validateCronExpr(expr string) error {
	fields := strings.Fields(expr)
	if !strings.HasPrefix(expr, "@") && len(fields) != 5 {
		return errors.NewBadRequestError(fmt.Sprintf("cron 须为 5 字段（分 时 日 月 周）或 @daily/@every 等简语，收到 %d 字段", len(fields)))
	}
	sch, err := cron.Parse(expr)
	if err != nil {
		return errors.NewBadRequestError("cron 表达式非法: " + err.Error())
	}
	if sch.Next(time.Now()).IsZero() {
		return errors.NewBadRequestError(fmt.Sprintf("cron 表达式 %q 无未来触发点（如 2 月 30 日类恒不存在的时刻），请修正后重试", expr))
	}
	return nil
}

// nextFireCron 下一触发锚点：错拍向前锚定（spec §4.3 周期不补跑）——锚点已过时从 now 重算。
func nextFireCron(expr string, from time.Time) (time.Time, error) {
	sch, err := cron.Parse(expr)
	if err != nil {
		return time.Time{}, err
	}
	next := sch.Next(from)
	if next.IsZero() {
		return time.Time{}, fmt.Errorf("cron 表达式 %q 无未来触发点", expr)
	}
	if !next.After(time.Now()) {
		next = sch.Next(time.Now())
	}
	return next, nil
}

// PreviewCron cron 预览：未来至多 5 次触发时刻（RFC3339）。
func (s *AutomationSvc) PreviewCron(expr string) ([]string, error) {
	if err := validateCronExpr(expr); err != nil {
		return nil, err
	}
	sch, _ := cron.Parse(expr)
	times := cron.NextSchedule(sch, time.Now(), 5)
	out := make([]string, 0, len(times))
	for _, t := range times {
		out = append(out, t.Format(time.RFC3339))
	}
	return out, nil
}

// validateCluster 集群目标须为启用中的 kubeconfig 凭证——校验缺席会变成「定时任务到点
// 才炸/静默空转 N 天」，创建/更新时就明说（netguard 同款前移纪律）。
func (s *AutomationSvc) validateCluster(ctx context.Context, cluster string) error {
	if cluster == "" {
		return nil
	}
	names, err := repo.ListEnabledKubeconfigNames(ctx, s.db)
	if err != nil {
		return errors.NewBadRequestError("集群凭证校验失败，请重试")
	}
	for _, n := range names {
		if n == cluster {
			return nil
		}
	}
	return errors.NewBadRequestError(fmt.Sprintf("cluster %q 不是启用中的 kubeconfig 凭证（「配置」页维护）", cluster))
}

// ─── CRUD ───

func newAutomationID() string { return "auto-" + randChars(10) }

// normalizeSpec 校验入参并填充缺省值（entry/overlap/状态列）。
func normalizeSpec(a *model.Automation, requireFutureRunAt bool) error {
	if strings.TrimSpace(a.Title) == "" {
		return errors.NewBadRequestError("title 必填（建议保留排期原话，如「每天早上9点巡检」）")
	}
	a.Title = textutil.TruncEllipsis(strings.TrimSpace(a.Title), 128)
	at, err := validateSpec(a.TriggerType, a.CronExpr, optionalTime(a.RunAt), a.Entry, a.Input, a.Host, a.OverlapPolicy, a.MaxRuns)
	if err != nil {
		return err
	}
	if a.Entry == "" {
		a.Entry = "patrol"
	}
	// 目标二态互斥（意图驱动创建同款语义）：集群目标非空时 host 置空——到点会话由
	// Session.Create 的集群缺省专家/粘性语义自然接管。
	if a.Cluster = strings.TrimSpace(a.Cluster); a.Cluster != "" {
		a.Host = ""
	}
	if a.OverlapPolicy == "" {
		a.OverlapPolicy = "skip"
	}
	if a.TriggerType == "run_at" {
		if requireFutureRunAt && !at.After(time.Now()) {
			return errors.NewBadRequestError("run_at 必须为未来时刻")
		}
		a.RunAt = at
		a.CronExpr = ""
	} else {
		a.RunAt = nil
	}
	return nil
}

func optionalTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(time.RFC3339)
}

// Create 新建规则：校验 → 配额 → 落库 → 计算并预约首拍 → 审计。
func (s *AutomationSvc) Create(ctx context.Context, a *model.Automation, operator string) (*model.Automation, error) {
	if err := normalizeSpec(a, true); err != nil {
		return nil, err
	}
	// 集群目标凭证校验（normalizeSpec 已做二态互斥：cluster 非空 → host 置空）。
	if err := s.validateCluster(ctx, a.Cluster); err != nil {
		return nil, err
	}
	// 执行策略模式（spec 2026-09-14）：非空须合法；空=confirm（会话层缺省档兜底）。
	if a.PolicyMode = strings.TrimSpace(a.PolicyMode); a.PolicyMode != "" && !policy.ValidMode(a.PolicyMode) {
		return nil, errors.NewBadRequestError(fmt.Sprintf("policy_mode 非法: %q（confirm|auto|plan|full）", a.PolicyMode))
	}
	if a.ExpertSlug = strings.TrimSpace(a.ExpertSlug); a.ExpertSlug != "" {
		if err := s.validateExpert(a.ExpertSlug); err != nil {
			return nil, err
		}
	}
	n, err := repo.CountAutomations(ctx, s.db)
	if err != nil {
		return nil, err
	}
	if int(n) >= s.quota() {
		return nil, errors.NewConflictError(fmt.Sprintf("自动化规则数已达上限（%d），请先清理不再使用的规则", s.quota()))
	}
	a.ID = newAutomationID()
	a.Enabled = true
	a.Status = "active"
	a.CreatedBy = operator
	if err := repo.CreateAutomation(ctx, s.db, a); err != nil {
		return nil, err
	}
	if err := s.scheduleNext(ctx, a, time.Now(), false); err != nil {
		// 首拍预约失败不能保留规则：扫描兜底带 next_run_at IS NOT NULL 过滤、定时任务
		// 未挂——NULL 锚点规则两头都接不到，只能静默休眠到重启/编辑（注释承诺的
		// 「兜底周期性重试」对该路径不成立）。回滚建规让调用方拿到明确错误，重试即可。
		_, _ = repo.DeleteAutomation(ctx, s.db, a.ID)
		return nil, fmt.Errorf("首拍预约失败，规则未创建（可重试）: %w", err)
	}
	s.emitAudit(ctx, eventbus.EventAutomationCreated, a, map[string]any{"operator": operator})
	return a, nil
}

// Update 更新规则：触发面变更才重算锚点/复活完结态（旧锚点在途任务由 HandleFire 锚点校验丢弃）；普通编辑不动排期。
func (s *AutomationSvc) Update(ctx context.Context, id string, in *model.Automation, operator string) (*model.Automation, error) {
	a, err := repo.GetAutomation(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	// 触发面是否变化：决定锚点重算与 completed 复活——改标题/输入等不动排期，
	// 已完结（一次性已触发 / max_runs 达标）的规则不被一次普通编辑意外复活重触发。
	sameRunAt := in.RunAt == nil || (a.RunAt != nil && in.RunAt.Unix() == a.RunAt.Unix())
	triggerChanged := (in.TriggerType != "" && in.TriggerType != a.TriggerType) ||
		(in.CronExpr != "" && in.CronExpr != a.CronExpr) ||
		(in.RunAt != nil && !sameRunAt)
	// 标题/入口/输入/主机/重叠/上限可改；触发面（trigger_type/cron/run_at）只在请求携带时替换
	if in.Title != "" {
		a.Title = in.Title
	}
	if in.Entry != "" {
		a.Entry = in.Entry
	}
	if in.Input != "" {
		a.Input = in.Input
	}
	if in.Host != "" {
		a.Host = in.Host // MVP：host 只支持覆盖不支持清空（清空=删除重建）
	}
	if in.Cluster != "" {
		// 集群目标覆盖：须为启用中的 kubeconfig 凭证；二态互斥（选集群即清 host）。
		if err := s.validateCluster(ctx, strings.TrimSpace(in.Cluster)); err != nil {
			return nil, err
		}
		a.Cluster = strings.TrimSpace(in.Cluster)
		a.Host = ""
	}
	if in.ExpertSlug != "" {
		// 绑定专家覆盖：只校验请求携带值——存量值不复查（专家后来停用不该卡死普通编辑）。
		if err := s.validateExpert(strings.TrimSpace(in.ExpertSlug)); err != nil {
			return nil, err
		}
		a.ExpertSlug = strings.TrimSpace(in.ExpertSlug) // MVP：同 host 只覆盖不清空（清空=删除重建）
	}
	if pm := strings.TrimSpace(in.PolicyMode); pm != "" {
		// 执行策略模式覆盖（spec 2026-09-14）：只覆盖不清空（改回确认模式=显式传 confirm）。
		if !policy.ValidMode(pm) {
			return nil, errors.NewBadRequestError(fmt.Sprintf("policy_mode 非法: %q（confirm|auto|plan|full）", pm))
		}
		a.PolicyMode = pm
	}
	if in.OverlapPolicy != "" {
		a.OverlapPolicy = in.OverlapPolicy
	}
	if in.MaxRuns > 0 {
		a.MaxRuns = in.MaxRuns
	}
	if in.TriggerType != "" {
		a.TriggerType = in.TriggerType
	}
	if in.CronExpr != "" {
		a.CronExpr = in.CronExpr
	}
	if in.RunAt != nil {
		a.RunAt = in.RunAt
	}
	if err := normalizeSpec(a, false); err != nil {
		return nil, err
	}
	if triggerChanged {
		// 重算锚点：cron 从 now 起算（任务 ID 幂等，同锚点重复预约无副作用）；run_at 用新时刻。
		// 旧锚点的在途任务到点被 HandleFire 锚点校验丢弃，不会双链并行。
		var next time.Time
		if a.TriggerType == "cron" {
			if next, err = nextFireCron(a.CronExpr, time.Now()); err != nil {
				return nil, errors.NewBadRequestError("cron 表达式非法: " + err.Error())
			}
		} else {
			next = *a.RunAt
		}
		a.NextRunAt = &next
	}
	if err := repo.UpdateAutomationSpec(ctx, s.db, a); err != nil {
		return nil, err
	}
	// 复活仅限触发面变化：completed 规则改了排期 → 按新排期重新起跑
	if triggerChanged && a.Status != "active" {
		if err := s.db.WithContext(ctx).Model(&model.Automation{}).Where("id = ?", id).
			Update("status", "active").Error; err != nil {
			return nil, err
		}
		a.Status = "active"
	}
	if triggerChanged && a.Enabled && a.NextRunAt != nil {
		s.armTask(a.ID, *a.NextRunAt) // 停用中的规则不挂任务（启用时 SetEnabled 会重挂）
	}
	s.emitAudit(ctx, eventbus.EventAutomationUpdated, a, map[string]any{"operator": operator})
	return a, nil
}

// SetEnabled 启停：只改开关，已挂任务到点自愈丢弃（不续约），恢复启用由 ArmAll/扫描兜底重挂。
func (s *AutomationSvc) SetEnabled(ctx context.Context, id string, enabled bool, operator string) (*model.Automation, error) {
	ok, err := repo.SetAutomationEnabled(ctx, s.db, id, enabled)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.NewNotFoundError(fmt.Sprintf("自动化不存在: %s", id))
	}
	a, err := repo.GetAutomation(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	if enabled && a.Status == "active" {
		if err := s.scheduleNext(ctx, a, time.Now(), false); err != nil {
			// 开关已落库但预约失败：如实报错（UI 提示重试）——NULL 锚点规则扫描兜底
			// 接不到，静默成功会让用户误以为已排期（重启 ArmAll 可自愈）。
			s.errorf("自动化启用预约失败: id=%s err=%v", id, err)
			return a, fmt.Errorf("已启用但排期预约失败，请稍后重试: %w", err)
		}
	}
	s.emitAudit(ctx, eventbus.EventAutomationToggled, a, map[string]any{"operator": operator, "enabled": enabled})
	return a, nil
}

// Delete 硬删规则（run 历史保留）；已挂任务到点发现规则缺失即丢弃（spec §4.2 自愈）。
func (s *AutomationSvc) Delete(ctx context.Context, id, operator string) error {
	ok, err := repo.DeleteAutomation(ctx, s.db, id)
	if err != nil {
		return err
	}
	if !ok {
		return errors.NewNotFoundError(fmt.Sprintf("自动化不存在: %s", id))
	}
	s.emitAudit(ctx, eventbus.EventAutomationDeleted, &model.Automation{ID: id}, map[string]any{"operator": operator})
	return nil
}

// List 全量规则（新建在前）。
func (s *AutomationSvc) List(ctx context.Context) ([]model.Automation, error) {
	return repo.ListAutomations(ctx, s.db)
}

// Runs 运行历史分页（规则删除后仍可查——历史独立保留，spec「删除=硬删规则、历史留追溯」）。
func (s *AutomationSvc) Runs(ctx context.Context, automationID string, limit, offset int) ([]model.AutomationRun, error) {
	return repo.ListAutomationRuns(ctx, s.db, automationID, limit, offset)
}

// TriggerNow 立即执行：绕过排期直接建一拍会话（人工显式意图，不受重叠 skip 约束、
// 不消耗 max_runs 配额、不动排期锚点）。run 的 fire_ts 取负时刻占位——与排期拍的锚点
// 唯一空间分离，规避「手动触发恰逢同秒排期拍」的唯一键碰撞。
func (s *AutomationSvc) TriggerNow(ctx context.Context, id, operator string) (*model.Session, error) {
	a, err := repo.GetAutomation(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	manual := -time.Now().Unix()
	run := &model.AutomationRun{AutomationID: a.ID, FireTS: manual, Status: model.AutomationRunCreated}
	created, err := repo.CreateAutomationRun(ctx, s.db, run)
	if err != nil {
		return nil, err
	}
	if !created {
		return nil, errors.NewConflictError("触发登记冲突，请重试")
	}
	sess, err := s.fireAndSettle(ctx, a, run)
	if err != nil {
		return nil, err
	}
	_ = repo.TouchAutomationLastRun(ctx, s.db, a.ID, sess.SessionID)
	s.emitAudit(ctx, eventbus.EventAutomationTriggered, a, map[string]any{"operator": operator, "manual": true, "session_id": sess.SessionID})
	metrics.ObserveAutomation("created")
	return sess, nil
}

// ─── FR-12 会话终态推送 ───

// SetOutcomeHook 注入终态回调（生产=notifier.AutomationOutcome；测试=记录器）。
func (s *AutomationSvc) SetOutcomeHook(fn func(a *model.Automation, sessionID, status, reason string, needsReview bool)) {
	s.outcomeHook = fn
}

// SetManualOutcomeHook 手工会话终态报告卡回调（notifyOutcome 手工分支 + 扫描兜底共用）。
func (s *AutomationSvc) SetManualOutcomeHook(f func(sessionID, title, entry, status, reason string, needsReview bool)) {
	s.manualOutcome = f
}

// NotifySessionOutcome 自动化触发会话的终态出口（实时入口）：failed/timed_out 或
// needs_review（结果存疑待复核）时经 hook 推送；succeeded/cancelled（用户主动）与
// 手工会话一律静默。由 main 的 bus 订阅者在 session_finished 时调用（进程内单点，
// 多副本各管各的编排）。注意：失败路径的 payload 只有 {"error":...} 不带 status
// （recovery/审批过期收敛同形），故 payload 缺 status 时回读会话行取权威终态。
// 实时通路建在有损总线上（progress.Bus 慢订阅丢帧是声明语义）——丢帧由
// SweepUnnotifiedOutcomes 周期补推，幂等锚点是 bq_session.outcome_notified_at。
func (s *AutomationSvc) NotifySessionOutcome(ctx context.Context, sessionID string, payload map[string]any) {
	status, _ := payload["status"].(string)
	// 接管续跑的伪 cancelled（steered/continued：会话实际回 created 继续跑）不是终态——
	// 标记会让该会话后续真实终态的丢帧落进 sweep 盲区（实弹审计发现），直接忽略不标记；
	// 真实 cancelled（用户主动）照常标记静默。
	if status == model.SessionCancelled {
		if _, steered := payload["steered"]; steered {
			return
		}
		if _, continued := payload["continued"]; continued {
			return
		}
	}
	_, needsReview := payload["needs_review"]
	reason, _ := payload["error"].(string)
	s.notifyOutcome(ctx, sessionID, status, needsReview, reason)
}

// notifyOutcome 终态出口共用核心（实时 watcher 与扫描兜底双入口）。标记语义：终态判定
// 完成（含「按设计静默」）即写 outcome_notified_at——标记在 hook 推送之后落库，宁可崩溃
// 窗口内重推一次（重复 IM），不可标记先行导致漏推（回丢帧老问题）。
func (s *AutomationSvc) notifyOutcome(ctx context.Context, sessionID, status string, needsReview bool, reason string) {
	if (s.outcomeHook == nil && s.manualOutcome == nil) || s.db == nil {
		return
	}
	if status == "" {
		var sess model.Session
		if err := s.db.WithContext(ctx).Select("status").
			Where("session_id = ?", sessionID).First(&sess).Error; err == nil {
			status = sess.Status
		}
	}
	switch status {
	case model.SessionFailed, model.SessionTimedOut, model.SessionSucceeded, model.SessionCancelled:
	default:
		return // 非终态：防御性忽略（不标记，等待终态事件）
	}
	a, err := repo.GetAutomationForSession(ctx, s.db, sessionID)
	if err != nil || a == nil {
		if err == nil && a == nil {
			// 真手工会话：终态报告卡（cancelled 静默；反查出错不推——自动化会话必有行，
			// 出错推成手工卡会张冠李戴）。
			s.notifyManualOutcome(ctx, sessionID, status, needsReview)
		}
		_ = repo.MarkSessionOutcomeNotified(ctx, s.db, sessionID, time.Now())
		return
	}
	// succeeded 是否 needs_review：实时路径由终态事件载荷携带；扫描兜底无 payload，
	// 读会话行持久化标记（HandleTask 收尾段落库），SessionHasFailedStep 仅作存量行回退
	//——验证低置信支无法由 failed-steps 重算覆盖（实弹审计发现）。
	if status == model.SessionSucceeded && !needsReview {
		var sess model.Session
		if serr := s.db.WithContext(ctx).Select("needs_review").
			Where("session_id = ?", sessionID).First(&sess).Error; serr != nil {
			return // 会话行读不到：不标记，留给 sweep 重试
		}
		if sess.NeedsReview {
			needsReview = true
		} else if has, herr := repo.SessionHasFailedStep(ctx, s.db, sessionID); herr != nil {
			return // 判据查询瞬时错误：不标记（标记即永久漏推 needs_review），留给 sweep 重试
		} else if has {
			needsReview = true
		}
	}
	if status == model.SessionSucceeded && !needsReview {
		_ = repo.MarkSessionOutcomeNotified(ctx, s.db, sessionID, time.Now())
		return // 成功且无复核：按设计静默
	}
	if status == model.SessionCancelled {
		_ = repo.MarkSessionOutcomeNotified(ctx, s.db, sessionID, time.Now())
		return // 用户主动取消：静默（steered 伪 cancelled 已在 NotifySessionOutcome 入口拦截）
	}
	if reason == "" && needsReview {
		reason = "处置验证未通过或内容降级，需人工复核" + failedStepSuffix(ctx, s.db, sessionID)
	}
	if reason == "" {
		reason = "会话按失败收敛（deny by default 或引擎异常）"
	}
	s.outcomeHook(a, sessionID, status, reason, needsReview)
	_ = repo.MarkSessionOutcomeNotified(ctx, s.db, sessionID, time.Now())
}

// notifyManualOutcome 手工会话终态报告卡（闭环第一公里）：succeeded 也推——与自动化
// 「成功静默」有意不同，值班把问题丢进来要的是结论送回手上；cancelled 不推（自己取消
// 的自己知道）。needs_review 判据读会话行持久化标记（与自动化侧同源）。
func (s *AutomationSvc) notifyManualOutcome(ctx context.Context, sessionID, status string, needsReview bool) {
	if s.manualOutcome == nil || s.db == nil {
		return
	}
	if status == model.SessionCancelled {
		return
	}
	var sess model.Session
	if err := s.db.WithContext(ctx).Select("title", "entry", "status", "needs_review").
		Where("session_id = ?", sessionID).First(&sess).Error; err != nil {
		return // 会话行读不到：不推（有损总线原则，不留半截卡）
	}
	if sess.NeedsReview {
		needsReview = true
	}
	reason := ""
	switch {
	case needsReview:
		reason = "处置验证未通过或内容降级，需人工复核" + failedStepSuffix(ctx, s.db, sessionID)
	case status == model.SessionSucceeded:
		reason = "会话正常收敛，诊断结论见报告"
	default:
		reason = "会话按失败收敛（deny by default 或引擎异常）"
	}
	s.manualOutcome(sessionID, sess.Title, sess.Entry, sess.Status, reason, needsReview)
}

// failedStepSuffix needs_review 通知的根因后缀：首个失败环节名随通知直达（此前固定话术
// 不带根因，运维收到还得开控制台查）。
func failedStepSuffix(ctx context.Context, db *gorm.DB, sessionID string) string {
	steps, err := repo.ListStepsBySession(ctx, db, sessionID)
	if err != nil {
		return ""
	}
	for _, st := range steps {
		if st.Status == statemachine.StatusFailed && st.AgentSlug != "" {
			return "（失败环节：" + st.AgentSlug + "）"
		}
	}
	return ""
}

// SweepUnnotifiedOutcomes FR-11/12 通知的扫描兜底：实时入口建在有损总线上，丢帧/崩溃
// 即静默漏推——此处周期扫描「已终态但未标记通知」的会话补推补建议，幂等由
// outcome_notified_at 保证。与 SweepDue 对预约丢失的兜底同构。返回本轮处理条数。
func (s *AutomationSvc) SweepUnnotifiedOutcomes(ctx context.Context, now time.Time) int {
	if (s.outcomeHook == nil && s.manualOutcome == nil) || s.db == nil {
		return 0
	}
	sessions, err := repo.ListSessionsUnnotifiedOutcome(ctx, s.db, now.Add(-24*time.Hour), 100)
	if err != nil {
		s.warnf("通知扫描兜底查询失败: %v", err)
		return 0
	}
	n := 0
	for i := range sessions {
		sess := &sessions[i]
		s.notifyOutcome(ctx, sess.SessionID, sess.Status, false, "")
		// 建议卡与通知同一丢帧面：succeeded 的巡检会话在此补一次 FR-11 判定
		//（MaybeSuggestAutomation 自带「本会话未建议过/无同质规则」幂等闸）。
		if sess.Status == model.SessionSucceeded {
			_ = s.MaybeSuggestAutomation(ctx, sess)
		}
		n++
	}
	return n
}
