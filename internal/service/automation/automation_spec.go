// 自动化 spec 校验/排程面（自 automation_svc.go 拆出）：触发器形态校验（once/cron/
// 手动）、cron 表达式校验与下次触发计算、目标集群校验与 spec 归一——纯函数族。
package automation

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/oagentkit/textx/textutil"
	"github.com/oekit/pkg/timex/cron"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"git.enjoye.top/enjoydream/bianque/internal/service/session"
)

// validateSpec 创建/更新共用校验（批次二十八：input/entry/host 规则改调会话侧
// session.ValidateSessionInput 真复用——到点即创建会话，同一约束同一文案；此前注释自称复用
// 实为复制且 entry 文案漏列 chain，与 validEntry 白名单不符）。
// cron 限 5 字段或 @ 简语：ekit Parse 兼容 6 字段（秒级），运维排期刻意不暴露。
// 批608:skipCron=true(scheduleRule 权威)时跳过 cron 表达式校验——cron 只是兼容展示产物,
// minute/hourly 单位无 cron 可校验;空 cron 也合法(展示侧走 HumanSummary)。
func validateSpec(triggerType, cronExpr, runAt, entry, input, host, overlap string, maxRuns int, skipCron bool) (*time.Time, error) {
	if entry == "" {
		entry = "patrol" // 自动化以巡检为主场景；显式入口见前端下拉
	}
	if err := session.ValidateSessionInput(entry, input, host); err != nil {
		return nil, err
	}
	switch overlap {
	case "", "skip":
	case "parallel":
	default:
		return nil, ekiterrors.NewBadRequestError(fmt.Sprintf("overlap 非法: %q（skip|parallel）", overlap))
	}
	if maxRuns < 0 {
		return nil, ekiterrors.NewBadRequestError("max_runs 不可为负（0=无限）")
	}
	var at *time.Time
	switch triggerType {
	case "cron":
		if skipCron {
			break
		}
		if err := validateCronExpr(cronExpr); err != nil {
			return nil, err
		}
	case "run_at":
		t, err := time.Parse(time.RFC3339, runAt)
		if err != nil {
			return nil, ekiterrors.NewBadRequestError("run_at 须为 RFC3339 时间（如 2026-09-12T09:00:00+08:00）: " + err.Error())
		}
		at = &t
	default:
		return nil, ekiterrors.NewBadRequestError(fmt.Sprintf("trigger_type 非法: %q（cron|run_at）", triggerType))
	}
	return at, nil
}

// validateCronExpr 表达式合法性：5 字段或 @ 简语/@every 时长；6 字段（秒级）拒绝。
// 除可解析外还须存在未来触发点（如 `0 0 30 2 *`——2 月 30 日永不存在，Parse 可过但
// Next 恒零值）：否则 Create 落库后永远算不出首拍锚点，规则静默休眠。
func validateCronExpr(expr string) error {
	fields := strings.Fields(expr)
	if !strings.HasPrefix(expr, "@") && len(fields) != 5 {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("cron 须为 5 字段（分 时 日 月 周）或 @daily/@every 等简语，收到 %d 字段", len(fields)))
	}
	sch, err := cron.Parse(expr)
	if err != nil {
		return ekiterrors.NewBadRequestError("cron 表达式非法: " + err.Error())
	}
	if sch.Next(time.Now()).IsZero() {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("cron 表达式 %q 无未来触发点（如 2 月 30 日类恒不存在的时刻），请修正后重试", expr))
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
		return time.Time{}, ekiterrors.Newf("cron 表达式 %q 无未来触发点", expr)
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

// PreviewSchedule schedule_rule 预览（批681）：未来至多 5 次，口径与 PreviewCron 一致。
// 调度数学单源在 Go——前端不复制一套 TS 调度器（语义漂移防线）。
func (s *AutomationSvc) PreviewSchedule(raw string) ([]string, error) {
	rule, err := ParseScheduleRule(raw)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, 5)
	cur := time.Now()
	for i := 0; i < 5; i++ {
		next, nerr := rule.NextAfter(cur)
		if nerr != nil {
			break // 无未来触发点：返回已得（与 PreviewCron 的宽容口径一致）
		}
		out = append(out, next.Format(time.RFC3339))
		cur = next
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
		return ekiterrors.NewBadRequestError("集群凭证校验失败，请重试")
	}
	if slices.Contains(names, cluster) {
		return nil
	}
	return ekiterrors.NewBadRequestError(fmt.Sprintf("cluster %q 不是启用中的 kubeconfig 凭证（「配置」页维护）", cluster))
}

// ─── CRUD ───

func newAutomationID() string { return "auto-" + common.RandChars(10) }

// normalizeSpec 校验入参并填充缺省值（entry/overlap/状态列）。
func normalizeSpec(a *model.Automation, requireFutureRunAt bool) error {
	if strings.TrimSpace(a.Title) == "" {
		return ekiterrors.NewBadRequestError("title 必填（建议保留排期原话，如「每天早上9点巡检」）")
	}
	a.Title = textutil.TruncEllipsis(strings.TrimSpace(a.Title), 128)
	hasScheduleRule := strings.TrimSpace(a.ScheduleRule) != ""
	at, err := validateSpec(a.TriggerType, a.CronExpr, optionalTime(a.RunAt), a.Entry, a.Input, a.Host, a.OverlapPolicy, a.MaxRuns, hasScheduleRule)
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
	if a.OverlapPolicy = strings.TrimSpace(a.OverlapPolicy); a.OverlapPolicy == "" {
		a.OverlapPolicy = "skip"
	}
	// scheduleRule 权威调度(批608):非空即权威——校验整体拒绝、cron_expr 退化为
	// CompatCron 兼容展示(调度不认它);空=存量 cron-only 规则,cron 权威(逐字不变)。
	// 锚点语义:改排期=anchorAt 重置为本次修改时刻(ZCode「每N分钟锚点」同款)。
	if a.ScheduleRule = strings.TrimSpace(a.ScheduleRule); hasScheduleRule {
		rule, perr := ParseScheduleRule(a.ScheduleRule)
		if perr != nil {
			return perr
		}
		if r := rule.CompatCron(); r != "" {
			a.CronExpr = r
		} else if a.TriggerType == "cron" {
			a.CronExpr = "" // minute/hourly 无兼容 cron:置空防旧值残留(展示侧走 HumanSummary)
		}
	}
	// run_at(一次性)不适用 scheduleRule——清掉防误带。
	if a.TriggerType == "run_at" {
		a.ScheduleRule = ""
	}
	if !hasScheduleRule && a.TriggerType == "cron" {
		// 存量 cron-only 路径的 cron 校验(逐字不变;validateSpec 里已按 skipCron 跳过,
		// 此处是 normalizeSpec 层的 cron-only 权威补校——run_at 无 cron 不走这里)。
		if err := validateCronExpr(a.CronExpr); err != nil {
			return err
		}
	}
	if a.TriggerType == "run_at" {
		if requireFutureRunAt && !at.After(time.Now()) {
			return ekiterrors.NewBadRequestError("run_at 必须为未来时刻")
		}
		a.RunAt = at
		a.CronExpr = ""
		a.ScheduleRule = "" // run_at 一次性:scheduleRule 只适用周期 cron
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
