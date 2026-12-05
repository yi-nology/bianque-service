package bianque

import (
	"context"
	"errors"
	"strings"

	plugin "git.enjoye.top/enjoydream/bianque/biz/model/plugin"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/markettool"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// market 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type marketHandlers struct{}

func (marketHandlers) ListMarket(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermPluginManage) {
		return
	}
	cat, err := deps.Plugins.MarketCatalog(ctx)
	if err != nil {
		codedRespOfStatus(c, 500, "市场目录取件失败: "+err.Error())
		return
	}
	resp := &plugin.ListMarketView{Entries: []*plugin.MarketEntryView{}, HubURL: cat.HubURL, GeneratedAt: cat.GeneratedAt}
	for _, e := range cat.Entries {
		resp.Entries = append(resp.Entries, mapMarketEntry(e))
	}
	mw.SuccessResp(c, resp)
}

// mapMarketEntry 服务层市场条目 → IDL 视图。
// 历史残留字段（1-4）：id=包名（与 name 同值，旧渲染面兼容）；category 恒空
// （index.json 无分类面）；installable=未装（已装再装会被「已存在」拒，升级走
// 既有 upgrade 端点）。version_stale 是 optional 字段——nil=未装（无过时概念）。
func mapMarketEntry(e service.MarketEntry) *plugin.MarketEntryView {
	v := &plugin.MarketEntryView{
		ID: e.Name, Name: e.Name, Category: "", Installable: !e.Installed,
		Version: e.Version, APIVersion: int32(e.APIVersion), Description: e.Description,
		Experts: e.Experts, Skills: int32(e.Skills), Changes: int32(e.Changes),
		Chain: e.Chain, Installed: e.Installed, InstalledVersion: e.InstalledVersion,
		RequiresCredentials: e.RequiresCredentials, UserConfig: int32(e.UserConfig),
	}
	if e.Installed {
		stale := e.VersionStale
		v.VersionStale = &stale
	}
	return v
}

func (marketHandlers) InstallMarketPlugin(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermPluginManage) {
		return
	}
	var req plugin.MarketInstallReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		codedRespOfStatus(c, 400, "缺少包名（路径 :name）")
		return
	}
	// 知情同意通道（批598）：市场路径与手工 bundle 安装同一披露闭环——
	// 服务端先拒（词面与手工安装同源）→ 前端弹披露 → 带标志重试。
	allowDestructive := false
	if req.AllowDestructiveTools != nil {
		allowDestructive = *req.AllowDestructiveTools
	}
	v, err := deps.Plugins.MarketInstall(ctx, name, allowDestructive, operatorOf(c))
	if err != nil {
		switch {
		case errors.Is(err, markettool.ErrPackNotFound):
			codedRespOfStatus(c, 404, "市场无此包: "+err.Error())
		case errors.Is(err, markettool.ErrHubIndexUnavailable):
			codedRespOfStatus(c, 502, "市场来源不可用: "+err.Error())
		default:
			codedRespOfStatus(c, 400, "市场安装失败: "+err.Error())
		}
		return
	}
	mw.SuccessResp(c, pluginOpView(v))
}

func (marketHandlers) UpgradeMarketPlugin(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermPluginManage) {
		return
	}
	var req plugin.MarketUpgradeReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		codedRespOfStatus(c, 400, "缺少包名（路径 :name）")
		return
	}
	// 知情同意通道（批599）：市场路径与手工 bundle 升级同一披露闭环——闸门词面↔
	// req 字段↔服务面透传三件套成对（批598 实弹纪律：不许再断一次）。
	allowDestructive := false
	if req.AllowDestructiveTools != nil {
		allowDestructive = *req.AllowDestructiveTools
	}
	v, err := deps.Plugins.MarketUpgrade(ctx, name, allowDestructive, operatorOf(c))
	if err != nil {
		switch {
		case errors.Is(err, markettool.ErrPackNotFound):
			codedRespOfStatus(c, 404, "市场无此包: "+err.Error())
		case errors.Is(err, markettool.ErrHubIndexUnavailable):
			codedRespOfStatus(c, 502, "市场来源不可用: "+err.Error())
		default:
			codedRespOfStatus(c, 400, "市场升级失败: "+err.Error())
		}
		return
	}
	mw.SuccessResp(c, pluginOpView(v))
}
