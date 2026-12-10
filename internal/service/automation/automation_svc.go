package automation

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/oekit/timertask"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"git.enjoye.top/enjoydream/bianque/internal/service/session"
	"github.com/oagentkit/toolgate/policy"
	"github.com/oekit/gormx/tenant"
	"github.com/yi-nology/goagent-kernel/contract"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

// AutomationSvc 定时自动化（spec 2026-09-11-automation）：规则 CRUD + 到点创建会话。
// 到点动作复用 SessionSvc.Create 全链（编排/审批/报告/凭证归因），自动化不提供任何绕过
// 审批的通道；调度面见 automation_runner.go（ekit timertask 链式续约 + 到期扫描兜底）。
type AutomationSvc struct {
	db       *gorm.DB
	bus      *eventbus.Bus
	sessions *session.SessionSvc
	notifier *common.Notifier
	log      scheduler.Logger
	// teams 团队域（批次一百零六入口平面团队化延伸；SetTeams 注入，可 nil=退化
	// global 语义——与 credential/im 同款降级）。
	teams *identity.TeamSvc

	// sessionCreator 会话创建缝（生产=SessionSvc.Create；测试注入假实现断言触发参数）。
	// creator 参数：自动化触发会话的身份标识（"automation:<id>"，提审分离链路起点）。
	sessionCreator func(ctx context.Context, entry, input, host, cluster, expertSlug, policyMode, creator string) (*model.Session, error)

	// nlLLM 自然语言创建 LLM 路由（批次一百七十九；SetNlLLM 注入，nil=NL 端点报未装配）。
	nlLLM *llm.ModelRouter
	// validateExpert 绑定执行专家校验缝（生产=SessionSvc.ValidateExpertSlug；测试注入假校验）。
	// 运行时 fire 降级判定专用——机器路径无团队语义（批次二百四十一豁免纪律）。
	validateExpert func(string) error
	// validateExpertFor 配置保存面校验缝（批次二百四十一团队派发闸：Create/Update
	// 人工路径校验团队链归属；nil=回落 validateExpert 无闸——测试注入免改）。
	validateExpertFor func(string, identity.Viewer) error
	// assetScope 本人可用面解析缝（批 680）：运行期按规则作者/手动触发者判定绑定专家
	// 是否被禁用（解析失败 fail-open——偏好存储抖动不掐死定时任务）。
	assetScope func(ctx context.Context, username string) (*agents.AssetScope, error)
	// backend 定时任务后端（装配方注入：standalone=Local / cluster=Redis；nil=仅扫描兜底兜住到期拍）。
	backend automationQueue
	// maxTotal 规则总数配额（conf automation.max_total；缺省 200）。
	maxTotal int
	// outcomeHook FR-12 终态推送缝（生产=notifier.AutomationOutcome；测试=记录器）。
	outcomeHook func(a *model.Automation, sessionID, status, reason string, needsReview bool) error
	// healthHook 连续失败健康告警缝（批681；生产=notifier.AutomationHealth；nil=不推）。
	healthHook func(a *model.Automation, streak, threshold int, autoPaused bool, lastReason string) error
	// outcomeSweep 补推扫描的「墙钟预算 + 轮转起点」（批次五百三十五）。此前一轮最多
	// 100 行、每行一次**同步**送达（8s 超时）= 800s，而扫描周期是 1min：webhook 一挂，
	// 这个 goroutine 就永远在跑同一轮，且因为永远从第 1 行重来，后面的行一条也轮不到。
	// 判据与告警回推同源（common.ScanRotation）：每行自带一次外部投递的扫描不能靠
	// 「失败整轮止步」止损，否则一个坏地址永久饿死其余行。
	//
	// 指针形态：实现单源 oekit/concurrency/scanrotation（批次五百七十），上游零值
	// 不可用（时钟未初始化）⇒ 一律经 common.NewScanRotation 构造（构造器已初始化）。
	outcomeSweep *common.ScanRotation
	// manualOutcome 手工会话终态报告卡缝（闭环第一公里，2026-09-19）：反查不到 automation
	// 的会话此前终态完全静默——值班把问题丢进来，结论只躺在控制台。nil=不推。
	manualOutcome func(sessionID, title, entry, status, reason string, needsReview bool) error
}

// automationQueue 定时任务后端最小面（=ekit timertask.TimerTask；测试可替身）。
type automationQueue interface {
	Send(ctx context.Context, task *timertask.Task) error
	Start(ctx context.Context) error
	PendingCount(ctx context.Context) (int64, error)
}

// NewAutomationSvc 构造（调度后端经 SetBackend 注入；notifier/log 可缺省）。
func NewAutomationSvc(db *gorm.DB, bus *eventbus.Bus, sessions *session.SessionSvc, notifier *common.Notifier) *AutomationSvc {
	s := &AutomationSvc{
		db:       db,
		bus:      bus,
		sessions: sessions,
		notifier: notifier,
		// 预算由每轮 Begin 的 outcomeSweepBudget 给（0=用 def）。
		outcomeSweep: common.NewScanRotation(0),
		sessionCreator: func(ctx context.Context, entry, input, host, cluster, expertSlug, policyMode, creator string) (*model.Session, error) {
			return sessions.Create(ctx, entry, input, host, cluster, expertSlug, policyMode, "", creator, identity.Viewer{})
		},
		validateExpert: func(slug string) error {
			if sessions == nil {
				return ekiterrors.NewBadRequestError("会话服务未装配，不可绑定专家")
			}
			return sessions.ValidateExpertSlug(slug)
		},
	}
	// 团队闸缝仅在会话服务在位时挂（nil=回落 validateExpert——测试直构免改）
	if sessions != nil {
		// creator 传空（配置保存是真人操作面，机器豁免交给运行时路径）；可用面闸
		// 必须另按操作者身份判——两件事不能共用一个入参（批 680 修：此前 creator=""
		// 把可用面闸一起跳过，规则可绑定操作者自己被禁用的专家）。
		s.validateExpertFor = func(slug string, v identity.Viewer) error {
			if err := sessions.ValidateExpertSlugFor(slug, v, ""); err != nil {
				return err
			}
			return sessions.ValidateExpertScopeFor(slug, v.Identity)
		}
	}
	return s
}

// SetAssetScopeProvider 注入本人可用面解析缝（批 680；组合根=assetscope.Resolve）。
// nil=不做运行期可用面判定（直构单测/极简装配）。
func (s *AutomationSvc) SetAssetScopeProvider(fn func(ctx context.Context, username string) (*agents.AssetScope, error)) {
	s.assetScope = fn
}

// SetValidateExpert 注入绑定专家校验缝（测试用）。
func (s *AutomationSvc) SetValidateExpert(fn func(string) error) { s.validateExpert = fn }

// validateExpertSlugFor Create/Update 人工路径校验入口（批次二百四十一：优先团队闸缝）。
func (s *AutomationSvc) validateExpertSlugFor(slug string, v identity.Viewer) error {
	if s.validateExpertFor != nil {
		return s.validateExpertFor(slug, v)
	}
	if s.validateExpert == nil {
		return ekiterrors.NewBadRequestError("会话服务未装配，不可绑定专家")
	}
	return s.validateExpert(slug)
}

// SetTeams 注入团队域（批次一百零六；组合根装配）。
func (s *AutomationSvc) SetTeams(t *identity.TeamSvc) { s.teams = t }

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
// 委托 PublishEvent 唯一出口——此前本处漏 logredact 脱敏、且用请求 ctx（请求取消连坐
// 丢审计），批次二十七 §3 收敛修复。
func (s *AutomationSvc) emitAudit(ctx context.Context, typ string, a *model.Automation, extra map[string]any) {
	payload := map[string]any{"id": a.ID, "title": a.Title, "trigger_type": a.TriggerType, "entry": a.Entry}
	maps.Copy(payload, extra)
	common.PublishEvent(s.db, s.bus, "", "", nil, typ, "info", payload, func(err error) {
		s.warnf("自动化审计落库失败: type=%s id=%s err=%v", typ, a.ID, err)
	})
}

// ─── 校验与表达式 ───

// Create 新建规则：校验 → 配额 → 落库 → 计算并预约首拍 → 审计。
func (s *AutomationSvc) Create(ctx context.Context, a *model.Automation, v identity.Viewer) (*model.Automation, error) {
	// 团队作用域守卫（批次一百零六，入口平面同款）：admin 任意含全局；成员须挂本队。
	mine := identity.MineTeamsOf(ctx, s.teams, v)
	if !identity.EntryTeamWriteAllowed(v, a.TeamID, mine) {
		return nil, ekiterrors.NewForbiddenError("全局规则仅管理员可建；团队规则须挂本队")
	}
	if err := identity.EntryTeamClaimable(ctx, s.db, s.teams, v, "", a.TeamID, mine); err != nil {
		return nil, err
	}
	if err := normalizeSpec(a, true); err != nil {
		return nil, err
	}
	// 失败处理阈值归一（批681）：0=缺省 3，越界 400。
	th, err := normalizeFailureThreshold(a.FailureThreshold)
	if err != nil {
		return nil, err
	}
	a.FailureThreshold = th
	// 集群目标凭证校验（normalizeSpec 已做二态互斥：cluster 非空 → host 置空）。
	if err := s.validateCluster(ctx, a.Cluster); err != nil {
		return nil, err
	}
	// 执行策略模式（spec 2026-09-14）：非空须合法；空=confirm（会话层缺省档兜底）。
	if a.PolicyMode = strings.TrimSpace(a.PolicyMode); a.PolicyMode != "" && !policy.ValidMode(a.PolicyMode) {
		return nil, ekiterrors.NewBadRequestError(fmt.Sprintf("policy_mode 非法: %q（confirm|auto|plan|full）", a.PolicyMode))
	}
	if a.ExpertSlug = strings.TrimSpace(a.ExpertSlug); a.ExpertSlug != "" {
		if err := s.validateExpertSlugFor(a.ExpertSlug, v); err != nil {
			return nil, err
		}
	}
	n, err := repo.CountAutomations(ctx, s.db)
	if err != nil {
		return nil, err
	}
	if int(n) >= s.quota() {
		return nil, ekiterrors.NewConflictError(fmt.Sprintf("自动化规则数已达上限（%d），请先清理不再使用的规则", s.quota()))
	}
	a.ID = newAutomationID()
	a.Enabled = true
	a.Status = "active"
	a.CreatedBy = v.Identity
	// scheduleRule 权威(批608):首拍锚点=规则下一拍(锚点/日历语义),覆盖 scheduleNext
	// 的 cron 计算——cron 只是兼容展示,调度只认 scheduleRule。
	if a.ScheduleRule != "" {
		rule, err := ParseScheduleRule(a.ScheduleRule)
		if err != nil {
			return nil, err // normalizeSpec 已校验,此处兜底
		}
		next, err := rule.NextAfter(time.Now())
		if err != nil {
			return nil, ekiterrors.NewBadRequestError("schedule_rule 无未来触发点: " + err.Error())
		}
		a.NextRunAt = &next
	}
	if err := repo.CreateAutomation(ctx, s.db, a); err != nil {
		return nil, err
	}
	if err := s.scheduleNext(ctx, a, time.Now(), false); err != nil {
		// 首拍预约失败不能保留规则：扫描兜底带 next_run_at IS NOT NULL 过滤、定时任务
		// 未挂——NULL 锚点规则两头都接不到，只能静默休眠到重启/编辑（注释承诺的
		// 「兜底周期性重试」对该路径不成立）。回滚建规让调用方拿到明确错误，重试即可。
		_, _ = repo.DeleteAutomation(ctx, s.db, a.ID)
		return nil, ekiterrors.Wrap(err, "首拍预约失败，规则未创建（可重试）")
	}
	s.emitAudit(ctx, eventbus.EventAutomationCreated, a, map[string]any{"operator": v.Identity})
	return a, nil
}

// Update 更新规则：触发面变更才重算锚点/复活完结态（旧锚点在途任务由 HandleFire 锚点校验丢弃）；普通编辑不动排期。
// 批次一百零六接 Viewer：非 admin 仅本队规则；团队覆盖同 host 只覆盖不清空 MVP（改回全局=删除重建）。
func (s *AutomationSvc) Update(ctx context.Context, id string, in *model.Automation, v identity.Viewer) (*model.Automation, error) {
	a, err := repo.GetAutomation(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	mine := identity.MineTeamsOf(ctx, s.teams, v)
	if !identity.EntryTeamWriteAllowed(v, a.TeamID, mine) {
		return nil, ekiterrors.NewForbiddenError("仅管理员或本队成员可改该规则")
	}
	if in.TeamID != "" {
		if err := identity.EntryTeamClaimable(ctx, s.db, s.teams, v, a.TeamID, in.TeamID, mine); err != nil {
			return nil, err
		}
		a.TeamID = in.TeamID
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
		if err := s.validateExpertSlugFor(strings.TrimSpace(in.ExpertSlug), v); err != nil {
			return nil, err
		}
		a.ExpertSlug = strings.TrimSpace(in.ExpertSlug) // MVP：同 host 只覆盖不清空（清空=删除重建）
	}
	if pm := strings.TrimSpace(in.PolicyMode); pm != "" {
		// 执行策略模式覆盖（spec 2026-09-14）：只覆盖不清空（改回确认模式=显式传 confirm）。
		if !policy.ValidMode(pm) {
			return nil, ekiterrors.NewBadRequestError(fmt.Sprintf("policy_mode 非法: %q（confirm|auto|plan|full）", pm))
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
	// scheduleRule 覆盖(批608):ClearScheduleRule=显式改回 cron-only;携带非空=覆盖(改排期=
	// anchorAt 重置为修改时刻,由 normalizeSpec/重锚面处理);未携带不动(部分提交)。
	if in.ClearScheduleRule {
		a.ScheduleRule = ""
	} else if in.ScheduleRule != "" {
		a.ScheduleRule = in.ScheduleRule
	}
	// triggerChanged 须纳入 scheduleRule 覆盖:改排期即触发面变更(决定锚点重算与完结复活)。
	if in.ClearScheduleRule || in.ScheduleRule != "" {
		triggerChanged = true
	}
	// 失败处理（批681，部分提交语义）：阈值 0/未携带=不改；开关靠 AutoPauseSet 区分。
	if in.FailureThreshold > 0 {
		th, terr := normalizeFailureThreshold(in.FailureThreshold)
		if terr != nil {
			return nil, terr
		}
		a.FailureThreshold = th
	}
	if in.AutoPauseSet {
		a.AutoPauseOnFailure = in.AutoPauseOnFailure
	}
	if err := normalizeSpec(a, false); err != nil {
		return nil, err
	}
	if triggerChanged {
		// 重算锚点：scheduleRule 权威用规则下一拍;cron-only 用 cron 从 now 起算;
		// run_at 用新时刻。旧锚点的在途任务到点被 HandleFire 锚点校验丢弃，不会双链并行。
		var next time.Time
		switch {
		case a.TriggerType == "run_at":
			next = *a.RunAt
		case a.ScheduleRule != "":
			rule, rerr := ParseScheduleRule(a.ScheduleRule)
			if rerr != nil {
				return nil, rerr
			}
			if next, rerr = rule.NextAfter(time.Now()); rerr != nil {
				return nil, ekiterrors.NewBadRequestError("schedule_rule 无未来触发点: " + rerr.Error())
			}
		default:
			if next, err = nextFireCron(a.CronExpr, time.Now()); err != nil {
				return nil, ekiterrors.NewBadRequestError("cron 表达式非法: " + err.Error())
			}
		}
		a.NextRunAt = &next
	}
	if err := repo.UpdateAutomationSpec(ctx, s.db, a); err != nil {
		return nil, err
	}
	// 复活仅限触发面变化：completed 规则改了排期 → 按新排期重新起跑
	if triggerChanged && a.Status != "active" {
		// 状态写必须经 repo 单源（bq_automation.status 的写者门禁：直接 Update
		// 会让第二个写者绕过「谁能改规则状态」的判据）。
		if err := repo.SetAutomationStatus(ctx, s.db, id, "active"); err != nil {
			return nil, err
		}
		a.Status = "active"
	}
	if triggerChanged && a.Enabled && a.NextRunAt != nil {
		s.armTask(a.ID, *a.NextRunAt) // 停用中的规则不挂任务（启用时 SetEnabled 会重挂）
	}
	s.emitAudit(ctx, eventbus.EventAutomationUpdated, a, map[string]any{"operator": v.Identity})
	return a, nil
}

// SetEnabled 启停——批608 起映射生命周期四态（status 单源，enabled 是兼容读面）：
//   - enabled=false → pause（active→paused，清 next_run_at 不再预约下一拍；已挂任务到点自愈丢弃）
//   - enabled=true  → resume/restart：paused→active 重锚 now；failed→active 清 last_error 重锚；
//     completed（一次性已触发/已达上限）→ 409 明确错误「请复制重建」（不静默复活重触发）；
//     已 active → 幂等（重挂预约）。
//
// 状态写一律经 repo 原语（write-owner 门禁：bq_automation.status 写者单源），每条迁移
// 带 CAS 谓词防复活（ZCode markDispatched 同款纪律）。批次一百零六：非 admin 仅本队规则。
func (s *AutomationSvc) SetEnabled(ctx context.Context, id string, enabled bool, v identity.Viewer) (*model.Automation, error) {
	a, err := repo.GetAutomation(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	if !identity.EntryTeamWriteAllowed(v, a.TeamID, identity.MineTeamsOf(ctx, s.teams, v)) {
		return nil, ekiterrors.NewForbiddenError("仅管理员或本队成员可启停该规则")
	}
	if enabled {
		if a.Status == model.AutomationStatusCompleted {
			return nil, ekiterrors.NewConflictError("该任务已完结（一次性已触发/已达上限），请复制重建后再启用")
		}
		if a.Status == model.AutomationStatusActive {
			// 已 active：幂等重挂预约（现有 armTask 幂等,同锚点重复预约无副作用）。
			if err := s.scheduleNext(ctx, a, time.Now(), false); err != nil {
				return a, ekiterrors.Wrap(err, "重挂预约失败，请稍后重试")
			}
		} else {
			// paused/failed → active（CAS 带 from 谓词）。
			from := a.Status
			ok, err := repo.TransitionAutomationStatus(ctx, s.db, id, from, model.AutomationStatusActive, false)
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, ekiterrors.NewConflictError(fmt.Sprintf("规则状态已变更（现为非 %s），请刷新后重试", from))
			}
			if from == model.AutomationStatusFailed {
				// restart 清失败留痕。
				_ = repo.ClearAutomationLastError(ctx, s.db, id)
			}
		}
	} else {
		if a.Status != model.AutomationStatusActive {
			// 非 active 无需 pause（completed 本就完结；paused/failed 已停）。
			return a, nil
		}
		if ok, err := repo.TransitionAutomationStatus(ctx, s.db, id, model.AutomationStatusActive, model.AutomationStatusPaused, true); err != nil {
			return nil, err
		} else if !ok {
			return nil, ekiterrors.NewConflictError("规则状态已变更，请刷新后重试")
		}
	}
	a, err = repo.GetAutomation(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	// resume/restart 后重锚（pause 路径锚点已清,active 幂等路径锚点已有效）。
	if enabled && a.Status == model.AutomationStatusActive && a.NextRunAt == nil {
		if err := s.scheduleNext(ctx, a, time.Now(), false); err != nil {
			s.errorf("自动化启用预约失败: id=%s err=%v", id, err)
			return a, ekiterrors.Wrap(err, "已启用但排期预约失败，请稍后重试")
		}
		a, _ = repo.GetAutomation(ctx, s.db, id)
	}
	s.emitAudit(ctx, eventbus.EventAutomationToggled, a, map[string]any{"operator": v.Identity, "enabled": enabled})
	return a, nil
}

// Delete 硬删规则（run 历史保留）；已挂任务到点发现规则缺失即丢弃（spec §4.2 自愈）。
// 批次一百零六：非 admin 仅本队规则。
func (s *AutomationSvc) Delete(ctx context.Context, id string, v identity.Viewer) error {
	a, err := repo.GetAutomation(ctx, s.db, id)
	if err != nil {
		return err
	}
	if !identity.EntryTeamWriteAllowed(v, a.TeamID, identity.MineTeamsOf(ctx, s.teams, v)) {
		return ekiterrors.NewForbiddenError("仅管理员或本队成员可删该规则")
	}
	ok, err := repo.DeleteAutomation(ctx, s.db, id)
	if err != nil {
		return err
	}
	if !ok {
		return ekiterrors.NewNotFoundError(fmt.Sprintf("自动化不存在: %s", id))
	}
	s.emitAudit(ctx, eventbus.EventAutomationDeleted, &model.Automation{ID: id, TeamID: a.TeamID}, map[string]any{"operator": v.Identity})
	return nil
}

// List 全量规则（新建在前）。批次一百零六接 Viewer 过滤：admin 全量；成员=全局+本队。
func (s *AutomationSvc) List(ctx context.Context, v identity.Viewer) ([]model.Automation, error) {
	rows, err := repo.ListAutomations(ctx, s.db)
	if err != nil {
		return nil, err
	}
	if v.Admin() {
		return rows, nil
	}
	mine := identity.MineTeamsOf(ctx, s.teams, v)
	return identity.TeamRowsVisible(rows, mine, func(r model.Automation) string { return r.TeamID }), nil
}

// RecentRuns 列表健康条数据（批681）：每条规则最近 limit 条运行，一条窗口查询取全
// （handler 不直连 repo——依赖方向纪律）。
func (s *AutomationSvc) RecentRuns(ctx context.Context, ids []string, limit int) (map[string][]model.AutomationRun, error) {
	return repo.ListAutomationRunDigests(ctx, s.db, ids, limit)
}

// Runs 运行历史分页（规则删除后仍可查——历史独立保留，spec「删除=硬删规则、历史留追溯」）。
// 批次一百零六：不可见规则的运行历史一并守卫（admin 全量；成员=全局+本队规则的
// history）；规则已硬删时无团队可守卫——放行查历史（删除后留痕可溯契约）。
// 批次一百七十四：空 automationID=全局簿记模式（统一运行视图）——可见规则集（admin
// 全量；成员=全局+本队）的跨规则最近运行，定时触发 skipped/failed 在统一面显形。
func (s *AutomationSvc) Runs(ctx context.Context, automationID string, limit, offset int, v identity.Viewer) ([]model.AutomationRun, error) {
	if automationID == "" {
		rows, err := repo.ListAutomations(ctx, s.db)
		if err != nil {
			return nil, err
		}
		if !v.Admin() {
			mine := identity.MineTeamsOf(ctx, s.teams, v)
			rows = identity.TeamRowsVisible(rows, mine, func(r model.Automation) string { return r.TeamID })
		}
		ids := make([]string, 0, len(rows))
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
		return repo.ListAutomationRunsGlobal(ctx, s.db, ids, limit, offset)
	}
	var row model.Automation
	err := s.db.WithContext(ctx).Select("team_id").Where("id = ?", automationID).First(&row).Error
	if err == gorm.ErrRecordNotFound {
		return repo.ListAutomationRuns(ctx, s.db, automationID, limit, offset)
	}
	if err != nil {
		return nil, err
	}
	mine := identity.MineTeamsOf(ctx, s.teams, v)
	if !v.Admin() && !identity.TeamRowVisible(row.TeamID, mine) {
		return nil, ekiterrors.NewForbiddenError("仅管理员或本队成员可查该规则运行历史")
	}
	return repo.ListAutomationRuns(ctx, s.db, automationID, limit, offset)
}

// TriggerNow 立即执行：绕过排期直接建一拍会话（人工显式意图，不受重叠 skip 约束、
// 不消耗 max_runs 配额、不动排期锚点）。run 的 fire_ts 取负时刻占位——与排期拍的锚点
// 唯一空间分离，规避「手动触发恰逢同秒排期拍」的唯一键碰撞。批次一百零六：非 admin
// 仅本队规则。
func (s *AutomationSvc) TriggerNow(ctx context.Context, id string, v identity.Viewer) (*model.Session, error) {
	a, err := repo.GetAutomation(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	if !identity.EntryTeamWriteAllowed(v, a.TeamID, identity.MineTeamsOf(ctx, s.teams, v)) {
		return nil, ekiterrors.NewForbiddenError("仅管理员或本队成员可触发该规则")
	}
	manual := -time.Now().Unix()
	// 手动拍同样生成 trace（M6）：与定时拍同构，运行历史/会话/日志三面可互查。
	run := &model.AutomationRun{
		AutomationID: a.ID, FireTS: manual, Status: model.AutomationRunCreated,
		TraceID: newAutomationTraceID(),
	}
	created, err := repo.CreateAutomationRun(ctx, s.db, run)
	if err != nil {
		return nil, err
	}
	if !created {
		return nil, ekiterrors.NewConflictError("触发登记冲突，请重试")
	}
	sess, err := s.fireAndSettle(ctx, a, run, v.Identity)
	if err != nil {
		return nil, err
	}
	_ = repo.TouchAutomationLastRun(ctx, s.db, a.ID, sess.SessionID)
	s.emitAudit(ctx, eventbus.EventAutomationTriggered, a, map[string]any{
		"operator": v.Identity, "manual": true, "session_id": sess.SessionID, "trace_id": run.TraceID,
	})
	metrics.ObserveAutomation("created")
	return sess, nil
}

// ─── FR-12 会话终态推送 ───

// SetOutcomeHook 注入终态回调（生产=notifier.AutomationOutcome；测试=记录器）。
func (s *AutomationSvc) SetOutcomeHook(fn func(a *model.Automation, sessionID, status, reason string, needsReview bool) error) {
	s.outcomeHook = fn
}

// SetManualOutcomeHook 手工会话终态报告卡回调（notifyOutcome 手工分支 + 扫描兜底共用）。
func (s *AutomationSvc) SetManualOutcomeHook(f func(sessionID, title, entry, status, reason string, needsReview bool) error) {
	s.manualOutcome = f
}

// SetHealthHook 注入连续失败健康告警回调（批681；nil=不推）。
func (s *AutomationSvc) SetHealthHook(fn func(a *model.Automation, streak, threshold int, autoPaused bool, lastReason string) error) {
	s.healthHook = fn
}

// NotifySessionOutcome 自动化触发会话的终态出口（实时入口）：failed/timed_out 或
// needs_review（结果存疑待复核）时经 hook 推送；succeeded/cancelled（用户主动）与
// 手工会话一律静默。由 main 的 bus 订阅者在 session_finished 时调用（进程内单点，
// 多副本各管各的编排）。注意：失败路径的 payload 只有 {"error":...} 不带 status
// （recovery/审批过期收敛同形），故 payload 缺 status 时回读会话行取权威终态。
// 实时通路建在有损总线上（progress.Bus 慢订阅丢帧是声明语义）——丢帧由
// SweepUnnotifiedOutcomes 周期补推，幂等锚点是 bq_session.outcome_notified_at。
func (s *AutomationSvc) NotifySessionOutcome(ctx context.Context, sessionID string, payload map[string]any) {
	// 实时入口由后台总线订阅调用，ctx 无身份：creator 强制谓词把裸 ctx 归一成
	// default 桶——admin/团队会话行读不到（终态卡实时路径恒 record not found，
	// FR-11 定时化建议同样读不到；扫描兜底因显式 WithoutScope 能补但晚一拍）。
	// 本函数语义=跨用户治理面（通知与标记的受众是全库会话），显式脱租户。
	ctx = tenant.WithoutScope(ctx)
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
// 完成（含「按设计静默」）即写 outcome_notified_at——**送达才落**（批次五百三十二）：hook 现在
// 返回错误（未送达），此时不落标记、留给 sweep 重试。宁可崩溃窗口内重推一次（重复 IM），
// 不可标记先行导致漏推（回丢帧老问题）。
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
	if !model.IsSessionTerminal(status) {
		return // 非终态：防御性忽略（不标记，等待终态事件）
	}
	a, err := repo.GetAutomationForSession(ctx, s.db, sessionID)
	if err != nil {
		// 反查出错：不推也不标记（自动化会话必有行，出错推成手工卡会张冠李戴；
		// 而标记了就是永久放弃这张卡）——留给 sweep 重试。
		s.warnf("终态通知反查自动化行失败（不标记，下轮重试）: session=%s err=%v", sessionID, err)
		return
	}
	// run 台账 outcome 回写（批608，FR-12 顺势接线）：会话终态落到该会话名下的 run 行——
	// automation 会话(a!=nil)终态即可回写,不等推送结果(推送是通知面,outcome 是台账面,
	// 二者解耦)。映射:succeeded→succeeded、needs_review→needs_review、其余→failed;
	// SetRunOutcomeBySession 幂等(只写空行)。best-effort:回写失败 warn 不炸推送。
	// 不单独发审计事件:outcome 是台账投影面,治理留痕由 automation_fired/toggled 承担。
	if a != nil {
		outcome := model.AutomationRunOutcomeFailed
		switch {
		case status == model.SessionSucceeded && !needsReview:
			outcome = model.AutomationRunOutcomeSucceeded
		case needsReview:
			outcome = model.AutomationRunOutcomeNeedsReview
		}
		if _, oerr := repo.SetRunOutcomeBySession(ctx, s.db, sessionID, outcome); oerr != nil {
			s.warnf("run 台账 outcome 回写失败: session=%s outcome=%s err=%v", sessionID, outcome, oerr)
		}
	}
	if a == nil {
		// 真手工会话：终态报告卡（cancelled 静默）。送达才落标记。
		if perr := s.notifyManualOutcome(ctx, sessionID, status, needsReview); perr != nil {
			s.warnf("手工终态卡未送达（不标记，下轮重试）: session=%s err=%v", sessionID, perr)
			return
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
	if herr := s.outcomeHook(a, sessionID, status, reason, needsReview); herr != nil {
		s.warnf("自动化终态卡未送达（不标记，下轮重试）: session=%s err=%v", sessionID, herr)
		return
	}
	_ = repo.MarkSessionOutcomeNotified(ctx, s.db, sessionID, time.Now())
}

// notifyManualOutcome 手工会话终态报告卡（闭环第一公里）：succeeded 也推——与自动化
// 「成功静默」有意不同，值班把问题丢进来要的是结论送回手上；cancelled 不推（自己取消
// 的自己知道）。needs_review 判据读会话行持久化标记（与自动化侧同源）。
func (s *AutomationSvc) notifyManualOutcome(ctx context.Context, sessionID, status string, needsReview bool) error {
	if s.manualOutcome == nil || s.db == nil {
		return nil
	}
	if status == model.SessionCancelled {
		return nil // 自己取消的自己知道：按设计静默（可落标记）
	}
	var sess model.Session
	if err := s.db.WithContext(ctx).Select("title", "entry", "status", "needs_review").
		Where("session_id = ?", sessionID).First(&sess).Error; err != nil {
		// 会话行读不到：不推（有损总线原则，不留半截卡），但**返回错误不落标记**——
		// 读失败可能是瞬时的，标记了就是永久放弃这张卡（批次五百三十二）。
		return err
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
	return s.manualOutcome(sessionID, sess.Title, sess.Entry, sess.Status, reason, needsReview)
}

// failedStepSuffix needs_review 通知的根因后缀：首个失败环节名随通知直达（此前固定话术
// 不带根因，运维收到还得开控制台查）。
func failedStepSuffix(ctx context.Context, db *gorm.DB, sessionID string) string {
	steps, err := repo.ListStepsBySession(ctx, db, sessionID)
	if err != nil {
		return ""
	}
	for _, st := range steps {
		if st.Status == contract.StatusFailed && st.AgentSlug != "" {
			return "（失败环节：" + st.AgentSlug + "）"
		}
	}
	return ""
}

// outcomeSweepBudget 单轮补推的墙钟预算（批次五百三十五）。单行一次同步送达（8s
// 超时）×100 行存量 = 800s，而本扫描周期是 1min——不设预算就会「故障时自伤」，且因
// 永远从第一行重来而饿死后面的行。
const outcomeSweepBudget = 20 * time.Second

// SweepUnnotifiedOutcomes FR-11/12 通知的扫描兜底：实时入口建在有损总线上，丢帧/崩溃
// 即静默漏推——此处周期扫描「已终态但未标记通知」的会话补推补建议，幂等由
// outcome_notified_at 保证。与 SweepDue 对预约丢失的兜底同构。返回本轮处理条数。
//
// 批次五百三十五：一轮有**墙钟预算**且**轮转起点**（common.ScanRotation）。这里不能
// 照搬审批/身份违规的「失败整轮止步」——那两个只有一个 webhook，而本扫描逐行投递、
// 失败原因可能是某一行的数据问题；止步会让一个坏行永久饿死其余行。
func (s *AutomationSvc) SweepUnnotifiedOutcomes(ctx context.Context, now time.Time) int {
	if (s.outcomeHook == nil && s.manualOutcome == nil) || s.db == nil {
		return 0
	}
	sessions, err := repo.ListSessionsUnnotifiedOutcome(ctx, s.db, now.Add(-24*time.Hour), 100)
	if err != nil {
		s.warnf("通知扫描兜底查询失败: %v", err)
		return 0
	}
	if len(sessions) == 0 {
		return 0
	}
	start, deadline := s.outcomeSweep.Begin(len(sessions), outcomeSweepBudget)
	attempted := 0
	for k := 0; k < len(sessions); k++ {
		if !time.Now().Before(deadline) {
			s.warnf("通知补推本轮预算用尽：已尝试 %d/%d 条（起点 %d），其余留待下轮", attempted, len(sessions), start)
			break
		}
		sess := &sessions[(start+k)%len(sessions)]
		s.notifyOutcome(ctx, sess.SessionID, sess.Status, false, "")
		// 建议卡与通知同一丢帧面：succeeded 的巡检会话在此补一次 FR-11 判定
		//（MaybeSuggestAutomation 自带「本会话未建议过/无同质规则」幂等闸）。
		if sess.Status == model.SessionSucceeded {
			_ = s.MaybeSuggestAutomation(ctx, sess)
		}
		attempted++
	}
	s.outcomeSweep.Advance(start, attempted, len(sessions))
	return attempted
}
