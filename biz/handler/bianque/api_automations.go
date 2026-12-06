package bianque

import (
	"context"

	automation "git.enjoye.top/enjoydream/bianque/biz/model/automation"
	common "git.enjoye.top/enjoydream/bianque/biz/model/common"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// automations 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type automationsHandlers struct{}

func (automationsHandlers) ListAutomations(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	list, err := deps.Automations.List(ctx, viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	// 列表健康条（批681）：一条窗口查询取每条规则最近 5 次运行；失败不拖垮名册。
	ids := make([]string, 0, len(list))
	for i := range list {
		ids = append(ids, list[i].ID)
	}
	digests, derr := deps.Automations.RecentRuns(ctx, ids, 5)
	if derr != nil {
		digests = nil
	}
	mw.SuccessResp(c, &automation.ListAutomationsView{Automations: toAutomationViews(list, digests)})
}

func (automationsHandlers) CreateAutomation(ctx context.Context, c *app.RequestContext) {
	var req automation.AutomationSpecReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	runAt, ok := parseRunAt(c, req.RunAt)
	if !ok {
		return
	}
	spec := &model.Automation{
		Title: req.Title, TriggerType: req.TriggerType, CronExpr: req.CronExpr, RunAt: runAt,
		Entry: req.Entry, Input: req.Input, Host: req.Host, Cluster: req.Cluster, ExpertSlug: req.ExpertSlug,
		OverlapPolicy: req.Overlap, MaxRuns: int(req.MaxRuns), PolicyMode: req.GetPolicyMode(),
		TeamID:       req.GetTeamID(),
		ScheduleRule: scheduleRuleIDLToJSON(req.ScheduleRule),
	}
	// 失败处理（批681）：nil=缺省（svc 归一为 3/false）。
	if req.FailureThreshold != nil {
		spec.FailureThreshold = int(*req.FailureThreshold)
	}
	if req.AutoPauseOnFailure != nil {
		spec.AutoPauseOnFailure = *req.AutoPauseOnFailure
	}
	a, err := deps.Automations.Create(ctx, spec, entryViewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &automation.CreateAutomationView{Automation: toAutomationView(a, nil)})
}

func (automationsHandlers) UpdateAutomation(ctx context.Context, c *app.RequestContext) {
	var req automation.UpdateAutomationReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	runAt, ok := parseRunAt(c, req.RunAt)
	if !ok {
		return
	}
	// ClearScheduleRule:携带 schedule_rule 字段但为 null/未携带难分——用「清空 cron_expr
	// 且 schedule_rule 为 null」近似不可靠;显式约定:req.ScheduleRule==nil 且 req.CronExpr
	// 非空 ⇒ 视为改回 cron-only(携带 cron 即意向)。故 Clear = (req.ScheduleRule==nil && req.CronExpr!="")。
	clearScheduleRule := req.ScheduleRule == nil && req.CronExpr != ""
	upd := &model.Automation{
		Title: req.Title, TriggerType: req.TriggerType, CronExpr: req.CronExpr, RunAt: runAt,
		Entry: req.Entry, Input: req.Input, Host: req.Host, Cluster: req.Cluster, ExpertSlug: req.ExpertSlug,
		OverlapPolicy: req.Overlap, MaxRuns: int(req.MaxRuns), PolicyMode: req.GetPolicyMode(),
		TeamID:            req.GetTeamID(),
		ScheduleRule:      scheduleRuleIDLToJSON(req.ScheduleRule),
		ClearScheduleRule: clearScheduleRule,
	}
	// 失败处理（批681，部分提交）：nil=不改；bool 靠 AutoPauseSet 携带标记区分。
	if req.FailureThreshold != nil {
		upd.FailureThreshold = int(*req.FailureThreshold)
	}
	if req.AutoPauseOnFailure != nil {
		upd.AutoPauseOnFailure = *req.AutoPauseOnFailure
		upd.AutoPauseSet = true
	}
	a, err := deps.Automations.Update(ctx, req.AutomationID, upd, entryViewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, toAutomationView(a, nil))
}

func (automationsHandlers) SetAutomationEnabled(ctx context.Context, c *app.RequestContext) {
	var req automation.SetAutomationEnabledReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	a, err := deps.Automations.SetEnabled(ctx, req.AutomationID, req.Enabled, entryViewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, toAutomationView(a, nil))
}

func (automationsHandlers) DeleteAutomation(ctx context.Context, c *app.RequestContext) {
	var req automation.AutomationIDReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if err := deps.Automations.Delete(ctx, req.AutomationID, entryViewerOf(c)); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &common.EmptyResp{})
}

func (automationsHandlers) TriggerAutomation(ctx context.Context, c *app.RequestContext) {
	var req automation.AutomationIDReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	sess, err := deps.Automations.TriggerNow(ctx, req.AutomationID, entryViewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &automation.TriggerAutomationView{SessionID: sess.SessionID, CaseID: sess.CaseID})
}

func (automationsHandlers) ListAutomationRuns(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	var req automation.AutomationRunsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	// 分页钳制单源在 repo（回落型）——handler 只透传原始值。
	limit, offset := int64(0), int64(0)
	if req.Limit != nil {
		limit = *req.Limit
	}
	if req.Offset != nil {
		offset = *req.Offset
	}
	// automation_id 缺省（optional，批次一百七十四）=全局簿记模式（服务端按可见规则集裁定）。
	automationID := ""
	if req.AutomationID != nil {
		automationID = *req.AutomationID
	}
	runs, err := deps.Automations.Runs(ctx, automationID, int(limit), int(offset), viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &automation.ListAutomationRunsView{Runs: toAutomationRunViews(runs)})
}

// AutomationExecOverview 执行概览（0.12.0）：近 N 天拍级计数 vs 上一同长窗口；
// 可见规则集口径与全局运行簿记同源（service 层裁定）。
func (automationsHandlers) AutomationExecOverview(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	var req automation.AutomationExecOverviewReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	days := 0
	if req.Days != nil {
		days = int(*req.Days)
	}
	ov, err := deps.Automations.ExecOverview(ctx, days, viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	daily := make([]*automation.AutomationExecDayView, 0, len(ov.Daily))
	for _, d := range ov.Daily {
		daily = append(daily, &automation.AutomationExecDayView{
			Date: d.Date, Succeeded: d.Succeeded, Failed: d.Failed, Skipped: d.Skipped,
		})
	}
	mw.SuccessResp(c, &automation.AutomationExecOverviewView{
		Days: int32(ov.Days), Total: ov.Total, Succeeded: ov.Succeeded, Failed: ov.Failed,
		Skipped: ov.Skipped, SuccessRate: ov.SuccessRate,
		PrevTotal: ov.PrevTotal, PrevSuccessRate: ov.PrevSuccessRate, Daily: daily,
	})
}

func (automationsHandlers) PreviewAutomationCron(ctx context.Context, c *app.RequestContext) {
	var req automation.CronPreviewReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	// 预览（批681）：schedule_rule 非空时优先——调度数学单源在后端。
	var times []string
	var err error
	if raw := req.GetScheduleRule(); raw != "" {
		times, err = deps.Automations.PreviewSchedule(raw)
	} else {
		times, err = deps.Automations.PreviewCron(req.Expr)
	}
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &automation.CronPreviewView{Times: times})
}

func (automationsHandlers) NlAutomationDraft(ctx context.Context, c *app.RequestContext) {
	// 自然语言草稿（批次一百七十九）：与 Create 同权 requireLogin——草稿不落库但消耗
	// LLM 调用，匿名面不开。
	if !requireLogin(ctx, c) {
		return
	}
	var req automation.AutomationNlDraftReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	d, err := deps.Automations.NlDraft(ctx, req.Text)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &automation.AutomationNlDraftView{
		Ok: d.OK, Title: d.Title, TriggerType: d.TriggerType, CronExpr: d.CronExpr,
		RunAt: d.RunAt, Entry: d.Entry, Input: d.Input, Host: d.Host, Message: d.Message,
	})
}
