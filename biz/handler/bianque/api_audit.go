package bianque

import (
	"context"

	audit "git.enjoye.top/enjoydream/bianque/biz/model/audit"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
)

// audit 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type auditHandlers struct{}

func (auditHandlers) ListAudit(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermAuditRead) {
		return
	}
	var req audit.ListAuditReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	events, err := deps.Credentials.Audit(ctx, req.TypePrefix, int(req.Limit), int(req.Offset))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &audit.AuditListView{Items: toAuditItemViews(events)}
	mw.SuccessResp(c, resp)
}
