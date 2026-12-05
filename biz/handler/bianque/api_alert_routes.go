package bianque

import (
	"context"

	alert "git.enjoye.top/enjoydream/bianque/biz/model/alert"
	common "git.enjoye.top/enjoydream/bianque/biz/model/common"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// alert_routes 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type alert_routesHandlers struct{}

// alertRouteViewOf 路由行 → 视图（isoTime 统一）。
func alertRouteViewOf(r *model.AlertRoute) *alert.AlertRouteView {
	return &alert.AlertRouteView{
		ID: int64(r.ID), Name: r.Name, Severity: r.Severity, Source: r.Source,
		Labels: r.Labels, Chain: r.Chain, TeamID: r.TeamID, Enabled: r.Enabled,
		Origin: r.Origin, CreatedBy: r.CreatedBy,
		CreatedAt: isoTime(r.CreatedAt), UpdatedAt: isoTime(r.UpdatedAt),
	}
}

func (alert_routesHandlers) ListAlertRoutes(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	rows, err := deps.AlertRoutes.List(ctx, viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &alert.AlertRouteList{Items: make([]*alert.AlertRouteView, 0, len(rows))}
	for i := range rows {
		resp.Items = append(resp.Items, alertRouteViewOf(&rows[i]))
	}
	mw.SuccessResp(c, resp)
}

func (alert_routesHandlers) CreateAlertRoute(ctx context.Context, c *app.RequestContext) {
	var req alert.AlertRouteSaveReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	row, err := deps.AlertRoutes.Create(ctx, service.AlertRouteInput{
		Name: req.Name, Severity: req.Severity, Source: req.Source, Labels: req.Labels,
		Chain: req.Chain, TeamID: req.TeamID, Enabled: req.Enabled,
	}, entryViewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, alertRouteViewOf(row))
}

func (alert_routesHandlers) UpdateAlertRoute(ctx context.Context, c *app.RequestContext) {
	var req alert.AlertRouteUpdateReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	row, err := deps.AlertRoutes.Update(ctx, uint64(req.ID), service.AlertRouteInput{
		Name: req.Name, Severity: req.Severity, Source: req.Source, Labels: req.Labels,
		Chain: req.Chain, TeamID: req.TeamID, Enabled: req.Enabled,
	}, entryViewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, alertRouteViewOf(row))
}

func (alert_routesHandlers) SetAlertRouteEnabled(ctx context.Context, c *app.RequestContext) {
	var req alert.AlertRouteEnabledReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	row, err := deps.AlertRoutes.SetEnabled(ctx, uint64(req.ID), req.Enabled, entryViewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, alertRouteViewOf(row))
}

func (alert_routesHandlers) DeleteAlertRoute(ctx context.Context, c *app.RequestContext) {
	var req alert.AlertRouteIDReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if err := deps.AlertRoutes.Delete(ctx, uint64(req.ID), entryViewerOf(c)); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &common.EmptyResp{})
}
