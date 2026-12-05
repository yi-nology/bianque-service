package bianque

import (
	"context"

	common "git.enjoye.top/enjoydream/bianque/biz/model/common"
	webhook "git.enjoye.top/enjoydream/bianque/biz/model/webhook"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
	ekiterrors "github.com/oekit/pkg/errors"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// webhook_sources 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type webhook_sourcesHandlers struct{}

// toWebhookSourceView 行 → 视图（secret 仅出参非空时序列化——创建/重置响应）。
func toWebhookSourceView(row *model.WebhookSource, secret string) *webhook.WebhookSourceView {
	v := &webhook.WebhookSourceView{
		Name: row.Name, Entry: row.Entry, ExpertSlug: row.ExpertSlug,
		Host: row.Host, Cluster: row.Cluster, Filters: row.Filters, Template: row.Template,
		SignatureRequired: row.SignatureRequired, RatePerMin: int32(row.RatePerMin),
		Enabled: row.Enabled, Secret: secret, Sink: row.Sink, TeamID: row.TeamID,
		CreatedAt: isoTime(row.CreatedAt), UpdatedAt: isoTime(row.UpdatedAt),
	}
	return v
}

func webhookSourceInputOf(name string, entry, expertSlug, host, cluster, filters, template string,
	sigRequired, enabled *bool, ratePerMin int32, sink, teamID string) service.WebhookSourceInput {
	return service.WebhookSourceInput{
		Name: name, Entry: entry, ExpertSlug: expertSlug, Host: host, Cluster: cluster,
		Filters: filters, Template: template,
		SignatureRequired: sigRequired, Enabled: enabled, RatePerMin: int(ratePerMin), Sink: sink,
		TeamID: teamID,
	}
}

func (webhook_sourcesHandlers) ListWebhookSources(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	rows, err := deps.Webhooks.ListSources(ctx, viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	items := make([]*webhook.WebhookSourceView, 0, len(rows))
	for i := range rows {
		items = append(items, toWebhookSourceView(&rows[i], ""))
	}
	mw.SuccessResp(c, &webhook.WebhookSourceList{Items: items})
}

func (webhook_sourcesHandlers) CreateWebhookSource(ctx context.Context, c *app.RequestContext) {
	var req webhook.CreateWebhookSourceReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	in := webhookSourceInputOf(req.Name, req.Entry, req.ExpertSlug, req.Host, req.Cluster,
		req.Filters, req.Template, req.SignatureRequired, req.Enabled, req.RatePerMin, req.Sink,
		req.TeamID)
	row, err := deps.Webhooks.Create(ctx, in, entryViewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, toWebhookSourceView(row, row.Secret))
}

func (webhook_sourcesHandlers) UpdateWebhookSource(ctx context.Context, c *app.RequestContext) {
	var req webhook.UpdateWebhookSourceReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	in := webhookSourceInputOf(req.Name, req.Entry, req.ExpertSlug, req.Host, req.Cluster,
		req.Filters, req.Template, req.SignatureRequired, req.Enabled, req.RatePerMin, req.Sink,
		req.TeamID)
	row, err := deps.Webhooks.Update(ctx, req.Name, in, entryViewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, toWebhookSourceView(row, ""))
}

func (webhook_sourcesHandlers) DeleteWebhookSource(ctx context.Context, c *app.RequestContext) {
	var req webhook.SourceNameReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	ok, err := deps.Webhooks.Delete(ctx, req.Name, entryViewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	if !ok {
		failCoded(ctx, c, ekiterrors.NewNotFoundError("事件源不存在"))
		return
	}
	mw.SuccessResp(c, &common.EmptyResp{})
}

func (webhook_sourcesHandlers) ResetWebhookSecret(ctx context.Context, c *app.RequestContext) {
	var req webhook.SourceNameReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	secret, err := deps.Webhooks.ResetSecret(ctx, req.Name, entryViewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &webhook.ResetSecretView{Name: req.Name, Secret: secret})
}

func (webhook_sourcesHandlers) ListWebhookEvents(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermWebhookRead) {
		return
	}
	var req webhook.ListWebhookEventsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	limit := 50
	if req.IsSetLimit() && int(req.GetLimit()) > 0 {
		limit = int(req.GetLimit())
	}
	rows, err := deps.Webhooks.ListEvents(ctx, req.Name, limit)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	items := make([]*webhook.WebhookEventView, 0, len(rows))
	for _, r := range rows {
		items = append(items, &webhook.WebhookEventView{
			ID: int64(r.ID), Source: r.Source, Status: r.Status, Reason: r.Reason,
			SessionID: r.SessionID, Payload: r.Payload, CreatedAt: isoTime(r.CreatedAt),
		})
	}
	mw.SuccessResp(c, &webhook.WebhookEventList{Items: items})
}
