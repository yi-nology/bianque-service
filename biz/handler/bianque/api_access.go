// access 域 handler（0.14.0 LoopForge「访问密钥」对齐）：
// 登录用户自助创建/列表/撤销个人访问密钥；明文只在创建响应出现一次。
//
// 安全边界：token 管理端点**只认登录态 JWT**——用访问密钥本身再签发密钥会把
// 一次泄漏放大成长期驻留，这里显式 403（auth 中间件注入的认证方式单源判定）。
package bianque

import (
	"context"
	"time"

	access "git.enjoye.top/enjoydream/bianque/biz/model/access"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

type accessHandlers struct{}

// rejectAccessTokenManagement 访问密钥不得管理访问密钥（返回 true=已写拒绝响应）。
func rejectAccessTokenManagement(c *app.RequestContext) bool {
	v, _ := c.Get(bianqueauth.AuthMethodContextKey)
	method, _ := v.(string)
	if method == bianqueauth.AuthMethodAccessToken {
		codedRespOfStatus(c, 403, "访问密钥不能管理访问密钥，请用登录态操作")
		return true
	}
	return false
}

func accessGuard(c *app.RequestContext) bool {
	return !rejectAccessTokenManagement(c)
}

func (accessHandlers) ListAccessTokens(ctx context.Context, c *app.RequestContext) {
	if !accessGuard(c) || !requireLogin(ctx, c) {
		return
	}
	var req access.ListAccessTokensReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if deps.AccessTokens == nil {
		codedRespOfStatus(c, 503, "访问密钥面未装配")
		return
	}
	rows, err := deps.AccessTokens.List(ctx, viewerOf(c), int(req.GetLimit()))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &access.AccessTokenList{Items: make([]*access.AccessTokenView, 0, len(rows))}
	for i := range rows {
		resp.Items = append(resp.Items, accessTokenViewOf(&rows[i]))
	}
	mw.SuccessResp(c, resp)
}

func (accessHandlers) CreateAccessToken(ctx context.Context, c *app.RequestContext) {
	if !accessGuard(c) || !requireLogin(ctx, c) {
		return
	}
	var req access.CreateAccessTokenReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if deps.AccessTokens == nil {
		codedRespOfStatus(c, 503, "访问密钥面未装配")
		return
	}
	row, secret, err := deps.AccessTokens.Create(ctx, viewerOf(c), req.Name, int(req.GetExpiresInDays()))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &access.CreateAccessTokenView{Token: accessTokenViewOf(row), Secret: secret})
}

func (accessHandlers) RevokeAccessToken(ctx context.Context, c *app.RequestContext) {
	if !accessGuard(c) || !requireLogin(ctx, c) {
		return
	}
	var req access.RevokeAccessTokenReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if deps.AccessTokens == nil {
		codedRespOfStatus(c, 503, "访问密钥面未装配")
		return
	}
	if err := deps.AccessTokens.Revoke(ctx, viewerOf(c), uint64(req.ID)); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &access.RevokeAccessTokenView{Revoked: true})
}

// accessTokenViewOf wire 映射单源（列表/创建响应同形；可选时间为 nil=不出现）。
func accessTokenViewOf(r *model.AccessToken) *access.AccessTokenView {
	v := &access.AccessTokenView{
		ID: int64(r.ID), Name: r.Name, Prefix: r.Prefix, Username: r.Username,
		ExpiresAt: r.ExpiresAt.Format(time.RFC3339),
		CreatedAt: r.CreatedAt.Format(time.RFC3339),
	}
	if r.LastUsedAt != nil {
		v.LastUsedAt = optStr(r.LastUsedAt.Format(time.RFC3339))
	}
	if r.RevokedAt != nil {
		v.RevokedAt = optStr(r.RevokedAt.Format(time.RFC3339))
	}
	return v
}
