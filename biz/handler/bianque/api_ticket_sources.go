package bianque

import (
	"context"

	common "git.enjoye.top/enjoydream/bianque/biz/model/common"
	ticket "git.enjoye.top/enjoydream/bianque/biz/model/ticket"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// ticket_sources 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type ticket_sourcesHandlers struct{}

func (ticket_sourcesHandlers) ListTicketSources(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	rows, err := deps.TicketSources.List(ctx, viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &ticket.TicketSourceList{Items: make([]*ticket.TicketSourceView, 0, len(rows))}
	for i := range rows {
		resp.Items = append(resp.Items, ticketSourceViewOf(&rows[i]))
	}
	mw.SuccessResp(c, resp)
}

func (ticket_sourcesHandlers) CreateTicketSource(ctx context.Context, c *app.RequestContext) {
	var req ticket.TicketSourceSaveReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	row, err := deps.TicketSources.Create(ctx, service.TicketSourceInput{
		Slug: req.GetSlug(), CredentialRef: req.GetCredentialRef(), JQL: req.GetJql(),
		Entry: req.GetEntry(), Project: req.GetProject(),
		PollIntervalSec: int(req.GetPollIntervalSec()), Enabled: req.Enabled,
		TeamID: req.GetTeamID(),
	}, entryViewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, ticketSourceViewOf(row))
}

func (ticket_sourcesHandlers) UpdateTicketSource(ctx context.Context, c *app.RequestContext) {
	var req ticket.TicketSourceUpdateReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	row, err := deps.TicketSources.Update(ctx, req.GetSlug(), service.TicketSourceInput{
		Slug: req.GetSlug(), CredentialRef: req.GetCredentialRef(), JQL: req.GetJql(),
		Entry: req.GetEntry(), Project: req.GetProject(),
		PollIntervalSec: int(req.GetPollIntervalSec()), Enabled: req.Enabled,
		TeamID: req.GetTeamID(),
	}, entryViewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, ticketSourceViewOf(row))
}

func (ticket_sourcesHandlers) SetTicketSourceEnabled(ctx context.Context, c *app.RequestContext) {
	var req ticket.TicketEnabledReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if err := deps.TicketSources.UpdateEnabled(ctx, req.GetSlug(), req.GetEnabled(), entryViewerOf(c)); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &common.EmptyResp{})
}

func (ticket_sourcesHandlers) DeleteTicketSource(ctx context.Context, c *app.RequestContext) {
	var req ticket.TicketSlugReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if _, err := deps.TicketSources.Delete(ctx, req.GetSlug(), entryViewerOf(c)); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &common.EmptyResp{})
}
