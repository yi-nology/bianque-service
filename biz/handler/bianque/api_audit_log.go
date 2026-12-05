package bianque

import (
	"context"
	"time"

	audit "git.enjoye.top/enjoydream/bianque/biz/model/audit"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
	ekiterrors "github.com/oekit/pkg/errors"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// audit_log 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type audit_logHandlers struct{}

func (audit_logHandlers) ListAuditLog(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermAuditRead) {
		return
	}
	var req audit.ListAuditLogReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if deps.Audit == nil {
		failCoded(ctx, c, ekiterrors.NewForbiddenError("审计面未启用（audit.enable=false）"))
		return
	}
	f := repo.AuditLogFilter{
		Actor: req.Actor, ActionPrefix: req.ActionPrefix,
		Limit: int(req.Limit), Offset: int(req.Offset),
	}
	if req.From != "" {
		t, err := time.Parse(time.RFC3339, req.From)
		if err != nil {
			failCoded(ctx, c, ekiterrors.NewBadRequestError("from 须为 RFC3339 时间"))
			return
		}
		f.From = t
	}
	if req.To != "" {
		t, err := time.Parse(time.RFC3339, req.To)
		if err != nil {
			failCoded(ctx, c, ekiterrors.NewBadRequestError("to 须为 RFC3339 时间"))
			return
		}
		f.To = t
	}
	rows, err := deps.Audit.List(ctx, f)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &audit.AuditLogListView{Items: make([]*audit.AuditLogItemView, 0, len(rows))}
	for _, r := range rows {
		resp.Items = append(resp.Items, &audit.AuditLogItemView{
			ID: int64(r.ID), Ts: r.Ts.Format(time.RFC3339Nano), Actor: r.Actor, Role: r.Role,
			Action: r.Action, ResourceType: r.ResourceType, ResourceID: r.ResourceID, IP: r.IP,
			Detail: string(r.Detail), PrevHash: r.PrevHash, Hash: r.Hash,
		})
	}
	mw.SuccessResp(c, resp)
}

func (audit_logHandlers) VerifyAuditLog(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermAuditRead) {
		return
	}
	var req audit.VerifyAuditLogReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if deps.Audit == nil {
		failCoded(ctx, c, ekiterrors.NewForbiddenError("审计面未启用（audit.enable=false）"))
		return
	}
	fromID := uint64(req.FromID)
	anchored := deps.Audit.GenesisAnchored() && fromID == 0
	res, err := deps.Audit.Verify(ctx, fromID, anchored)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &audit.VerifyAuditLogView{
		Ok: res.OK, Checked: res.Checked, FirstBrokenID: int64(res.FirstBrokenID),
		Reason: res.Reason, GenesisAnchored: anchored,
	})
}
