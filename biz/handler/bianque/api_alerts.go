package bianque

import (
	"context"
	"strings"

	alert "git.enjoye.top/enjoydream/bianque/biz/model/alert"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// alerts 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type alertsHandlers struct{}

func (alertsHandlers) AlertWebhook(ctx context.Context, c *app.RequestContext) {
	var req alert.AlertWebhookReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	auth := string(c.GetHeader("Authorization"))
	auth = strings.TrimPrefix(auth, "Bearer ")
	if !deps.Alerts.Authorize(auth) {
		codedRespOfStatus(c, 403, "告警 webhook 鉴权失败（需 alert.webhook_token 配置且 Bearer 匹配）")
		return
	}
	in := service.AlertInput{
		Source: req.Source, Fingerprint: req.Fingerprint, Severity: req.Severity,
		Title: req.Title, Labels: req.Labels, Annotations: req.Annotations, StartsAt: req.StartsAt,
		CallbackURL: req.CallbackURL,
	}
	res, err := deps.Alerts.Webhook(ctx, in)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &alert.AlertWebhookView{SessionID: res.SessionID, Deduped: res.Deduped, Merged: res.Merged})
}
