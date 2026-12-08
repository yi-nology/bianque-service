package bianque

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	common "git.enjoye.top/enjoydream/bianque/biz/model/common"
	requirement "git.enjoye.top/enjoydream/bianque/biz/model/requirement"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// requirements 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type requirementsHandlers struct{}

// failRequirement 需求域错误归一：repo 哨兵 ErrRequirementNotFound（缺失与不可见同答，
// 防枚举）→ 404；其余交 failCoded（coded/biz 错误透传，未知落 500）。
// 出处：M2c 走查实弹——已删/不存在 id 的 by-ID 读此前落 500 INTERNAL_ERROR。
func failRequirement(ctx context.Context, c *app.RequestContext, err error) {
	if errors.Is(err, repo.ErrRequirementNotFound) {
		failCoded(ctx, c, ekiterrors.NewNotFoundError("需求不存在或无权访问"))
		return
	}
	failCoded(ctx, c, err)
}

// requirementSessionIDs 列表/看板行内「关联会话」批量映射。展示面降级：查询失败=空映射
// （行内会话数缺失不拖垮列表主面），可见性门已在需求层把过。
func requirementSessionIDs(ctx context.Context, items []model.Requirement) map[string][]string {
	if deps.DB == nil || len(items) == 0 {
		return nil
	}
	ids := make([]string, 0, len(items))
	for i := range items {
		ids = append(ids, fmt.Sprintf("%d", items[i].ID))
	}
	m, err := repo.LinkedSessionIDsByRequirement(ctx, deps.DB, ids)
	if err != nil {
		return nil
	}
	return m
}

func (requirementsHandlers) ListRequirements(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !requireLogin(ctx, c) {
		return
	}
	limit := 50
	if v, err2 := strconv.Atoi(c.Query("limit")); err2 == nil && v > 0 {
		limit = v
	}
	if limit > 200 {
		limit = 200
	}
	items, next, err := deps.Requirements.ListPage(ctx, viewerOf(c),
		c.Query("cursor"), limit,
		strings.TrimSpace(c.Query("status")), strings.TrimSpace(c.Query("team")),
		strings.TrimSpace(c.Query("priority")),
		strings.TrimSpace(c.Query("q")), strings.TrimSpace(c.Query("assignee")),
		c.Query("unassigned") == "1" || c.Query("unassigned") == "true")
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	views := toRequirementViews(deps.Requirements, ctx, items, requirementSessionIDs(ctx, items))
	mw.SuccessResp(c, &requirement.RequirementList{Items: views, NextCursor: next})
}

func (requirementsHandlers) GetRequirementBoard(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !requireLogin(ctx, c) {
		return
	}
	counts, err := deps.Requirements.Board(ctx, viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	items, _, lerr := deps.Requirements.ListPage(ctx, viewerOf(c), "", 50, "", "", "", "", "", false)
	if lerr != nil {
		failCoded(ctx, c, lerr)
		return
	}
	views := toRequirementViews(deps.Requirements, ctx, items, requirementSessionIDs(ctx, items))
	runStatesWire := make(map[string]string, len(views))
	for i := range views {
		if views[i].RunState != nil {
			runStatesWire[fmt.Sprintf("%d", views[i].RequirementID)] = *views[i].RunState
		}
	}
	mw.SuccessResp(c, &requirement.RequirementBoard{Counts: counts, RunStates: runStatesWire})
}

func (requirementsHandlers) GetRequirement(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !requireLogin(ctx, c) {
		return
	}
	var req requirement.GetRequirementReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	row, ids, err := deps.Requirements.Get(ctx, uint64(req.RequirementID), viewerOf(c))
	if err != nil {
		failRequirement(ctx, c, err)
		return
	}
	mw.SuccessResp(c, toRequirementView(row, ids, requirementRunState(deps.Requirements, ctx, row)))
}

// requirementRunState single-row derived run state helper.
func requirementRunState(svc *service.RequirementSvc, ctx context.Context, row *model.Requirement) string {
	states, _ := svc.RunStates(ctx, []string{fmt.Sprintf("%d", row.ID)})
	return states[fmt.Sprintf("%d", row.ID)]
}

func (requirementsHandlers) CreateRequirement(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !requireLogin(ctx, c) {
		return
	}
	var req requirement.CreateRequirementReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	viewer := viewerOf(c)
	owner := ""
	if req.Owner != nil {
		owner = *req.Owner
	}
	if owner == "" {
		owner = viewer.Identity
	}
	row, dispatchErr, err := deps.Requirements.Create(ctx, req.Title, req.Priority, owner, req.TeamSlug, optVal(req.ChainSlug), viewer)
	if err != nil {
		failRequirement(ctx, c, err)
		return
	}
	out := &requirement.RequirementActionView{Requirement: toRequirementView(row, nil, "")}
	if dispatchErr != "" {
		out.DispatchError = optStr(dispatchErr) // 需求已建；界面可重试派发（不吞失败）
	}
	mw.SuccessResp(c, out)
}

func (requirementsHandlers) DispatchRequirement(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !requireLogin(ctx, c) {
		return
	}
	var req requirement.DispatchRequirementReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	sessID, row, err := deps.Requirements.Dispatch(ctx, uint64(req.RequirementID),
		optVal(req.ChainSlug), optVal(req.Input), optVal(req.Host), viewerOf(c))
	if err != nil {
		failRequirement(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &requirement.DispatchRequirementView{
		SessionID: sessID, ChainSlug: row.ChainSlug,
		Requirement: toRequirementView(row, nil, ""),
	})
}

func (requirementsHandlers) UpdateRequirement(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !requireLogin(ctx, c) {
		return
	}
	var req requirement.UpdateRequirementReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	in := service.RequirementUpdateInput{
		Title: req.Title, Priority: req.Priority, Owner: req.Owner, Status: req.Status,
	}
	row, err := deps.Requirements.Update(ctx, uint64(req.RequirementID), viewerOf(c), in)
	if err != nil {
		failRequirement(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &requirement.RequirementActionView{Requirement: toRequirementView(row, nil, requirementRunState(deps.Requirements, ctx, row))})
}

func (requirementsHandlers) DeliverRequirement(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !requireLogin(ctx, c) {
		return
	}
	var req requirement.GetRequirementReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	row, err := deps.Requirements.Deliver(ctx, uint64(req.RequirementID), viewerOf(c))
	if err != nil {
		failRequirement(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &requirement.RequirementActionView{Requirement: toRequirementView(row, nil, requirementRunState(deps.Requirements, ctx, row))})
}

func (requirementsHandlers) LinkRequirement(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !requireLogin(ctx, c) {
		return
	}
	var req requirement.LinkRequirementReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if !sessGuard(ctx, c, req.SessionID) {
		return
	}
	if err := deps.Requirements.LinkSession(ctx, uint64(req.RequirementID), req.SessionID, viewerOf(c)); err != nil {
		failRequirement(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &requirement.RequirementActionView{})
}

func (requirementsHandlers) UnlinkRequirement(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !requireLogin(ctx, c) {
		return
	}
	var req requirement.UnlinkRequirementReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if !sessGuard(ctx, c, req.SessionID) {
		return
	}
	if err := deps.Requirements.UnlinkSession(ctx, uint64(req.RequirementID), req.SessionID, viewerOf(c)); err != nil {
		failRequirement(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &requirement.RequirementActionView{})
}

func (requirementsHandlers) DeleteRequirement(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !requireLogin(ctx, c) {
		return
	}
	var req requirement.DeleteRequirementReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	force := false
	if req.Force != nil {
		force = *req.Force
	}
	if err := deps.Requirements.Delete(ctx, uint64(req.RequirementID), viewerOf(c), force); err != nil {
		failRequirement(ctx, c, err)
		return
	}
	mw.SuccessResp(c, new(common.EmptyResp))
}

// GetDeliveryAnalytics 交付分析（LoopForge 统计·交付 Tab）：四段漏斗 + 下钻 + 明细。
func (requirementsHandlers) GetDeliveryAnalytics(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !requireLogin(ctx, c) {
		return
	}
	var req requirement.DeliveryAnalyticsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	days := 30
	if req.Days != nil {
		days = int(*req.Days)
	}
	a, err := deps.Requirements.DeliveryAnalytics(ctx, viewerOf(c), days)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	out := &requirement.DeliveryAnalyticsView{
		Days: int32(a.Days), GeneratedAt: a.GeneratedAt,
		Funnel: &requirement.DeliveryFunnelView{
			Total: int32(a.Funnel.Total), Dispatched: int32(a.Funnel.Dispatched),
			Succeeded: int32(a.Funnel.Succeeded), Delivered: int32(a.Funnel.Delivered), Reopened: int32(a.Funnel.Reopened),
		},
		ByOwner:  make([]*requirement.DeliveryOwnerRowView, 0, len(a.ByOwner)),
		BySource: make([]*requirement.DeliverySourceRowView, 0, len(a.BySource)),
		ByChain:  make([]*requirement.DeliveryChainRowView, 0, len(a.ByChain)),
		Details:  make([]*requirement.DeliveryDetailRowView, 0, len(a.Details)),
	}
	for _, r := range a.ByOwner {
		out.ByOwner = append(out.ByOwner, &requirement.DeliveryOwnerRowView{
			Owner: r.Owner, Total: int32(r.Total), InProgress: int32(r.InProgress),
			Delivered: int32(r.Delivered), DeliveryPct: r.DeliveryPct,
		})
	}
	for _, r := range a.BySource {
		out.BySource = append(out.BySource, &requirement.DeliverySourceRowView{
			Source: r.Source, Total: int32(r.Total), Dispatched: int32(r.Dispatched), Delivered: int32(r.Delivered),
		})
	}
	for _, r := range a.ByChain {
		out.ByChain = append(out.ByChain, &requirement.DeliveryChainRowView{
			ChainSlug: r.ChainSlug, Total: int32(r.Total), Dispatched: int32(r.Dispatched),
			Succeeded: int32(r.Succeeded), Delivered: int32(r.Delivered), DeliveryPct: r.DeliveryPct,
		})
	}
	for _, r := range a.Details {
		out.Details = append(out.Details, &requirement.DeliveryDetailRowView{
			ID: int64(r.ID), Title: r.Title, Owner: r.Owner, Status: r.Status,
			DeliveryState: r.DeliveryState, SourceType: r.SourceType, ChainSlug: r.ChainSlug,
			LatestSessionState: r.LatestSessionState, SessionCount: int32(r.SessionCount),
			UpdatedAt: r.UpdatedAt.Format(time.RFC3339),
		})
	}
	mw.SuccessResp(c, out)
}
