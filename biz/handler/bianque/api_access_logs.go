package bianque

import (
	"context"
	"time"

	accesslog "git.enjoye.top/enjoydream/bianque/biz/model/accesslog"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
	ekiterrors "github.com/oekit/pkg/errors"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// access_logs 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type access_logsHandlers struct{}

func (access_logsHandlers) ListAccessLogs(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermAuditRead) {
		return
	}
	var req accesslog.ListAccessLogsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	f := repo.AccessLogFilter{
		Identity: req.Identity, IP: req.IP, PathPrefix: req.PathPrefix,
		Limit: int(req.Limit), Offset: int(req.Offset),
	}
	// 时间窗（RFC3339；解析失败 400——与 audit 面 ListAuditLog 同款口径）。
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
	rows, err := repo.ListAccessLogs(ctx, deps.DB, f)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &accesslog.AccessLogListView{Items: make([]*accesslog.AccessLogItemView, 0, len(rows))}
	for _, r := range rows {
		resp.Items = append(resp.Items, &accesslog.AccessLogItemView{
			ID: int64(r.ID), Ts: r.Ts.Format(time.RFC3339), IP: r.IP, RemoteIP: r.RemoteIP,
			Identity: r.Identity, Role: r.Role, Method: r.Method, Path: r.Path,
			SessionID: r.SessionID, Status: int32(r.Status), LatencyMs: r.LatencyMs, UserAgent: r.UserAgent,
		})
	}
	mw.SuccessResp(c, resp)
}
