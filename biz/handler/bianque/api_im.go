package bianque

import (
	"context"

	"github.com/cloudwego/hertz/pkg/protocol/consts"

	common "git.enjoye.top/enjoydream/bianque/biz/model/common"
	im "git.enjoye.top/enjoydream/bianque/biz/model/im"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// im 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type imHandlers struct{}

func (imHandlers) ListImChannels(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	items, err := deps.IM.Channels(ctx, viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &im.ImChannelsView{Items: make([]*im.ImChannelStatusView, 0, len(items))}
	for _, ch := range items {
		resp.Items = append(resp.Items, &im.ImChannelStatusView{
			ID: ch.Slug, Kind: ch.Kind, Running: ch.Running,
			Entry: ch.Entry, Host: ch.Host, Expert: ch.Expert,
			Enabled: ch.Enabled, GroupRouting: ch.GroupRouting,
			CredentialRef: ch.CredentialRef, Source: ch.Source,
			Error: ch.Error, Fixed: ch.Fixed, TeamID: ch.TeamID,
		})
	}
	c.JSON(consts.StatusOK, resp)
}

func (imHandlers) ListImBindings(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	rows, err := deps.IM.Bindings(ctx, 100, viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &im.ImBindingsView{Items: make([]*im.ImBindingItemView, 0, len(rows))}
	for _, r := range rows {
		resp.Items = append(resp.Items, &im.ImBindingItemView{
			ID: int64(r.ID), BindKey: r.BindKey, SessionID: r.SessionID,
			Creator: r.Creator, UpdatedAt: isoTime(r.UpdatedAt),
			ChatID: r.ChatID, SenderID: r.SenderID, RoutingMode: r.RoutingMode,
		})
	}
	c.JSON(consts.StatusOK, resp)
}

func (imHandlers) LoopbackInject(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermLoopbackManage) {
		return
	}
	var req im.LoopbackInjectReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if err := deps.IM.LoopbackInject(service.LoopbackInjectInput{
		Subject: req.Subject, Text: req.Text,
		ChatType: req.ChatType, Sender: req.Sender, AttachmentNames: req.AttachmentNames,
		Channel: req.Channel,
	}); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &common.EmptyResp{})
}

func (imHandlers) ListLoopbackOutbox(ctx context.Context, c *app.RequestContext) {
	// 回执是完整定稿诊断报告——与写面同档收紧（审查 P2-3）。
	if !requirePerm(ctx, c, bianqueauth.PermLoopbackManage) {
		return
	}
	var err error
	var req im.LoopbackOutboxReq
	err = c.BindAndValidate(&req)
	if err != nil {
		c.String(consts.StatusBadRequest, err.Error())
		return
	}
	items, err := deps.IM.LoopbackOutbox(req.GetSubject())
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &im.LoopbackOutboxView{Items: make([]*im.LoopbackOutboxItemView, 0, len(items))}
	for _, it := range items {
		resp.Items = append(resp.Items, &im.LoopbackOutboxItemView{
			Subject: it.Subject, ChatType: it.ChatType, Text: it.Text, At: isoTime(it.At),
		})
	}
	c.JSON(consts.StatusOK, resp)
}

func (imHandlers) CreateImChannel(ctx context.Context, c *app.RequestContext) {
	var req im.ImChannelSaveReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if err := deps.IM.CreateChannel(ctx, service.ChannelInput{
		Slug: req.GetSlug(), Kind: req.GetKind(), Enabled: req.GetEnabled(),
		Expert: req.GetExpert(), Entry: req.GetEntry(), Host: req.GetHost(),
		GroupRouting: req.GetGroupRouting(), CredentialRef: req.GetCredentialRef(),
		TeamID: req.GetTeamID(),
	}, entryViewerOf(c)); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &common.EmptyResp{})
}

func (imHandlers) UpdateImChannel(ctx context.Context, c *app.RequestContext) {
	var req im.ImChannelSaveReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if err := deps.IM.UpdateChannel(ctx, req.GetSlug(), service.ChannelInput{
		Slug: req.GetSlug(), Kind: req.GetKind(), Enabled: req.GetEnabled(),
		Expert: req.GetExpert(), Entry: req.GetEntry(), Host: req.GetHost(),
		GroupRouting: req.GetGroupRouting(), CredentialRef: req.GetCredentialRef(),
		TeamID: req.GetTeamID(),
	}, entryViewerOf(c)); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &common.EmptyResp{})
}

func (imHandlers) DeleteImChannel(ctx context.Context, c *app.RequestContext) {
	var req im.ImChannelSlugReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if err := deps.IM.DeleteChannel(ctx, req.GetSlug(), entryViewerOf(c)); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &common.EmptyResp{})
}

func (imHandlers) SetImChannelEnabled(ctx context.Context, c *app.RequestContext) {
	var req im.ImChannelEnabledReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if err := deps.IM.SetChannelEnabled(ctx, req.GetSlug(), req.GetEnabled(), entryViewerOf(c)); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &common.EmptyResp{})
}

func (imHandlers) TestImChannel(ctx context.Context, c *app.RequestContext) {
	var req im.ImChannelSlugReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	ok, detail := deps.IM.TestChannel(ctx, req.GetSlug(), entryViewerOf(c))
	mw.SuccessResp(c, &im.ImChannelTestView{Ok: ok, Detail: detail})
}

func (imHandlers) WecomVerify(ctx context.Context, c *app.RequestContext) {
	var q im.WecomCallbackQuery
	if !bindReq(c, &q, "请求参数非法") {
		return
	}
	ch := deps.IM.WecomCallbackChannel(c.Param("slug"))
	if ch == nil {
		c.String(consts.StatusNotFound, "wecom 通道未配置")
		return
	}
	plain, err := ch.VerifyURL(q.MsgSignature, q.Timestamp, q.Nonce, q.Echostr)
	if err != nil {
		c.String(consts.StatusBadRequest, err.Error())
		return
	}
	c.String(consts.StatusOK, plain)
}

func (imHandlers) WecomMessage(ctx context.Context, c *app.RequestContext) {
	q := im.WecomCallbackQuery{
		MsgSignature: c.Query("msg_signature"),
		Timestamp:    c.Query("timestamp"),
		Nonce:        c.Query("nonce"),
	}
	body := c.Request.Body()
	ch := deps.IM.WecomCallbackChannel(c.Param("slug"))
	if ch == nil {
		c.String(consts.StatusNotFound, "wecom 通道未配置")
		return
	}
	enc, sig, err := ch.HandleCallback(ctx, q.MsgSignature, q.Timestamp, q.Nonce, string(body))
	if err != nil {
		c.String(consts.StatusBadRequest, err.Error())
		return
	}
	c.Header("Content-Type", "application/json")
	_, _ = c.Write([]byte(enc))
	_ = sig
}
