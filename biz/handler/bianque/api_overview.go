package bianque

import (
	"context"
	"strings"
	"time"

	overview "git.enjoye.top/enjoydream/bianque/biz/model/overview"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// overview 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type overviewHandlers struct{}

func (overviewHandlers) GetOverview(ctx context.Context, c *app.RequestContext) {
	// 分享 token 不配看总览（批次一百六十）：anonymous 角色走 creator 空分支=全平台统计。
	if blockedShareReader(ctx, c) {
		return
	}
	viewer := viewerOf(c)
	creator := ""
	if viewer.LoggedIn() && !viewer.Admin() {
		creator = viewer.Identity
	}
	days, derr := parseOverviewDays(c)
	if derr != nil {
		failCoded(ctx, c, derr)
		return
	}
	ov, err := deps.Overview.Aggregate(ctx, creator, days)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &overviewExtResp{
		OverviewView: &overview.OverviewView{
			Sessions: &overview.OverviewSessionsView{
				Total: ov.Sessions.Total, Active: ov.Sessions.Active,
				WaitingApproval: ov.Sessions.WaitingApproval, Succeeded: ov.Sessions.Succeeded,
				Failed: ov.Sessions.Failed, Cancelled: ov.Sessions.Cancelled, Today: ov.Sessions.Today,
			},
			Usage: &overview.OverviewUsageView{
				PromptTokens: ov.Usage.PromptTokens, CompletionTokens: ov.Usage.CompletionTokens,
				LlmCalls: ov.Usage.LLMCalls, CostUsd: ov.Usage.CostUSD,
				Sessions7d: ov.Usage.Sessions7d, Since: ov.Usage.Since.Format(time.RFC3339),
			},
			Trend: make([]*overview.TrendPointView, 0, len(ov.Trend)),
			Assets: &overview.OverviewAssetsView{
				ExpertsEnabled: ov.Assets.ExpertsEnabled, ExpertsTotal: ov.Assets.ExpertsTotal,
				Skills: ov.Assets.Skills, McpEnabled: ov.Assets.McpEnabled, McpTotal: ov.Assets.McpTotal,
				Credentials: ov.Assets.Credentials, AutomationsActive: ov.Assets.AutomationsActive,
				Degraded: ov.Assets.Degraded,
			},
			ApprovalsPending: ov.ApprovalsPending,
			AgentDist:        make([]*overview.KeyCountView, 0, len(ov.AgentDist)),
			Llm:              &overview.OverviewLlmView{Mock: ov.LLM.Mock, Model: ov.LLM.Model},
		},
		WindowDays: ov.WindowDays,
		SessionsExt: &overviewSessionsExtResp{
			Completed: ov.Sessions.Completed, SuccessRate: ov.Sessions.SuccessRate,
			SuccessRatePrev: ov.Sessions.SuccessRatePrev,
		},
		UsageExt: &overviewUsageExtResp{
			SessionsPrev: ov.Usage.SessionsPrev, TokensPrev: ov.Usage.TokensPrev,
			LLMCallsPrev: ov.Usage.LLMCallsPrev, CostUSDPrev: ov.Usage.CostUSDPrev,
			DurationMin: ov.Usage.DurationMin,
		},
		Latency: ov.Latency, Quality: ov.Quality, Followups: ov.Followups,
		Route:    ov.Route, // 路由轨道观察（批次二百四十一 R3 看板，nil=卡隐藏）
		Failures: ov.Failures, Alerts: ov.Alerts,
	}
	if viewer.Admin() {
		resp.Brain = brainExtRespOf(ctx, deps.Brain) // 仅 admin：科室脑区聚合原料（二百二十三）
	}
	resp.Assets.Degraded = nonNil(resp.Assets.Degraded)
	for _, t := range ov.Trend {
		resp.Trend = append(resp.Trend, &overview.TrendPointView{
			Date: t.Date, Sessions: t.Sessions, Tokens: t.Tokens, CostUsd: t.CostUSD,
		})
	}
	resp.RecentAudit = toAuditItemViews(ov.RecentAudit)
	for _, a := range ov.AgentDist {
		resp.AgentDist = append(resp.AgentDist, &overview.KeyCountView{Key: a.Agent, N: a.N})
	}
	mw.SuccessResp(c, resp)
}

func (overviewHandlers) GetUsageReport(ctx context.Context, c *app.RequestContext) {
	// 团队用量切片分档（批次二百四十四，行业 admin 面板聚合用量标配）：admin 任意
	// 团队或空=全量；非 admin=本队团队长限传本队 slug（聚合用量非内容面，读档放宽
	// 到 owner 与「团队长看本队用量」语义对齐）；其余 403。
	v := entryViewerOf(c)
	var req overview.GetUsageReportReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	teamSlug := strings.TrimSpace(req.GetTeamSlug())
	if !v.Admin() {
		if teamSlug == "" || deps.Teams == nil || !v.LoggedIn() || !deps.Teams.IsOwner(ctx, teamSlug, v.Identity) {
			codedRespOfStatus(c, 403, "用量报表限管理员全量或本队团队长按团队切片")
			return
		}
	}
	rep, err := deps.Overview.UsageReport(ctx, int(req.GetDays()), teamSlug)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, usageReportRespOf(rep))
}

// efficiencyBucketWire 服务分桶 → thrift wire。
func efficiencyBucketWire(b service.EfficiencyBucket) *overview.EfficiencyBucketView {
	return &overview.EfficiencyBucketView{
		Bucket: b.Bucket, Sessions: int64(b.Sessions), Succeeded: int64(b.Succeeded),
		Failed: int64(b.Failed), Cancelled: int64(b.Cancelled), SuccessRate: b.SuccessRate,
		Tokens: b.Tokens, CostUsd: b.CostUSD, ManualDecisions: int64(b.ManualDecisions),
		AvgDurationMin: b.AvgDurationMin,
	}
}

// modeCountWires 档位分布 → wire（M5 收口 issue #5；空切片保持非 nil ⇒ JSON 出 []）。
func modeCountWires(list []service.ModeCount) []*overview.ModeCountView {
	out := make([]*overview.ModeCountView, 0, len(list))
	for _, m := range list {
		out = append(out, &overview.ModeCountView{Value: m.Value, Sessions: int64(m.Sessions)})
	}
	return out
}

func (overviewHandlers) GetEfficiencyReport(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermReportRead) {
		return
	}
	var req overview.GetEfficiencyReportReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	days, unit := 30, "day"
	if req.Days != nil {
		days = int(*req.Days)
	}
	if req.Bucket != nil {
		unit = *req.Bucket
	}
	rep, err := deps.Overview.EfficiencyReport(ctx, days, unit)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	out := &overview.EfficiencyReportView{
		Days: int32(rep.Days), BucketUnit: rep.BucketUnit, GeneratedAt: rep.GeneratedAt,
		Buckets:       make([]*overview.EfficiencyBucketView, 0, len(rep.Buckets)),
		Totals:        efficiencyBucketWire(rep.Totals),
		ConvModes:     modeCountWires(rep.ConvModes),
		PolicyModes:   modeCountWires(rep.PolicyModes),
		ThinkingModes: modeCountWires(rep.Thinking),
	}
	for _, b := range rep.Buckets {
		out.Buckets = append(out.Buckets, efficiencyBucketWire(b))
	}
	mw.SuccessResp(c, out)
}

// ExportEfficiencySVG 效能报表 SVG 直出（#21 残留）：自包含、无外部资源，可直接
// 作为邮件/工单附件（同 markdown 报告/SSE 例外面：不走 JSON 信封）。
func (overviewHandlers) ExportEfficiencySVG(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermReportRead) {
		return
	}
	var req overview.GetEfficiencyReportReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	days, unit := 30, "day"
	if req.Days != nil {
		days = int(*req.Days)
	}
	if req.Bucket != nil {
		unit = *req.Bucket
	}
	rep, err := deps.Overview.EfficiencyReport(ctx, days, unit)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	c.Header("Content-Disposition", `attachment; filename="`+service.EfficiencySVGFilename(rep)+`"`)
	c.Data(200, "image/svg+xml; charset=utf-8", service.EfficiencySVG(rep))
}
