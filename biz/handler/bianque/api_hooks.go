package bianque

import (
	"context"

	webhook "git.enjoye.top/enjoydream/bianque/biz/model/webhook"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/service"
	"github.com/yi-nology/gopkg/eventsrc"
)

// hooks 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type hooksHandlers struct{}

func (hooksHandlers) IngestWebhook(ctx context.Context, c *app.RequestContext) {
	var req webhook.IngestWebhookReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	body, _ := c.Body() // hertz 返回 (剩余未读, error)；请求体已全量入帧，错误按空体走载荷校验
	if len(body) > service.WebhookBodyMaxBytes {
		failCoded(ctx, c, ekiterrors.NewBadRequestError("载荷超过上限 512KB"))
		return
	}
	// 签名头双认（批次五百七十六）：canonical = X-Webhook-Signature（eventsrc 词表），
	// 旧头 X-Bianque-Signature 继续接受——存量发送方无需改。
	sig := string(c.GetHeader(string(eventsrc.HeaderSignature)))
	if sig == "" {
		sig = string(c.GetHeader("X-Bianque-Signature"))
	}
	res, err := deps.Webhooks.Ingest(ctx, req.Source,
		string(c.GetHeader("Authorization")), string(c.GetHeader("X-Webhook-Token")),
		sig, body)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &webhook.IngestWebhookView{Accepted: res.Accepted, Reason: res.Reason, SessionID: res.SessionID})
}
