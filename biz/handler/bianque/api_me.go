package bianque

import (
	"context"

	assetscope "git.enjoye.top/enjoydream/bianque/biz/model/assetscope"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// me 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type meHandlers struct{}

func (meHandlers) GetMyAssetSurface(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	v := viewerOf(c)
	if deps.AssetScopes == nil {
		codedRespOfStatus(c, 503, "用户可用面服务未装配")
		return
	}
	surface, err := assetScopeSurface(ctx, v.Identity)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, assetSurfaceView(v.Identity, surface))
}

func (meHandlers) SetMyAssetScope(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermAssetScopeSelf) {
		return
	}
	var req assetscope.SetAssetScopeReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	v := viewerOf(c)
	if deps.AssetScopes == nil {
		codedRespOfStatus(c, 503, "用户可用面服务未装配")
		return
	}
	if err := deps.AssetScopes.SetSelf(ctx, v.Identity, service.AssetScopeSets{
		Packs: req.Packs, Experts: req.Experts, MCPs: req.Mcps, Skills: req.Skills,
	}); err != nil {
		assetScopeErr(ctx, c, err)
		return
	}
	surface, err := assetScopeSurface(ctx, v.Identity)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, assetSurfaceView(v.Identity, surface))
}
