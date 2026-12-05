package bianque

import (
	"context"
	"net/url"
	"strings"

	"github.com/cloudwego/hertz/pkg/protocol/consts"

	auth "git.enjoye.top/enjoydream/bianque/biz/model/auth"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
)

// auth 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type authHandlers struct{}

func (authHandlers) Login(ctx context.Context, c *app.RequestContext) {
	var req auth.LoginReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	res, err := deps.Users.Login(ctx, req.Username, req.Password, req.ClientID, clientIP(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &auth.LoginResultView{Token: res.Token, Username: res.Username, Role: res.Role, DefaultPassword: res.DefaultPassword})
}

func (authHandlers) Register(ctx context.Context, c *app.RequestContext) {
	var req auth.RegisterReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	res, err := deps.Users.Register(ctx, req.Username, req.Password, req.InviteCode, req.ClientID, clientIP(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &auth.LoginResultView{Token: res.Token, Username: res.Username, Role: res.Role, DefaultPassword: res.DefaultPassword})
}

func (authHandlers) Me(ctx context.Context, c *app.RequestContext) {
	info, err := deps.Users.Me(ctx, viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &auth.MeView{Identity: info.Identity, Role: info.Role, Anonymous: info.Anonymous, Remaining: info.Remaining})
}

func (authHandlers) ChangePassword(ctx context.Context, c *app.RequestContext) {
	var req auth.ChangePasswordReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	// 改密返回**续发 token**（批次四百四十四）：改密递增令牌代次 ⇒ 调用方自己那枚
	// 也会作废 ⇒ 不续发就是「改完密码当场被登出」（引入代次机制时的行为回归）。
	tok, err := deps.Users.ChangePassword(ctx, viewerOf(c).Identity, req.OldPassword, req.NewPassword)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &auth.ChangePasswordView{Token: tok})
}

func (authHandlers) OidcStatus(ctx context.Context, c *app.RequestContext) {
	enabled := deps.Oidc != nil && deps.Oidc.Enabled()
	mw.SuccessResp(c, &auth.OidcStatusView{Enabled: enabled})
}

func (authHandlers) OidcLogin(ctx context.Context, c *app.RequestContext) {
	var req auth.OidcLoginReq
	if err := c.BindAndValidate(&req); err != nil {
		c.String(consts.StatusBadRequest, err.Error())
		return
	}
	if deps.Oidc == nil || !deps.Oidc.Enabled() {
		c.String(consts.StatusNotFound, "OIDC 未配置")
		return
	}
	loc, err := deps.Oidc.BeginLogin(ctx, oidcRedirectURI(c), strings.TrimSpace(req.ClientID))
	if err != nil {
		c.String(consts.StatusBadGateway, err.Error())
		return
	}
	c.Redirect(consts.StatusFound, []byte(loc))
}

func (authHandlers) OidcCallback(ctx context.Context, c *app.RequestContext) {
	var req auth.OidcCallbackReq
	if err := c.BindAndValidate(&req); err != nil {
		c.String(consts.StatusBadRequest, err.Error())
		return
	}
	landing := func(token, ssoErr string) {
		base := "/console/"
		if deps.Oidc != nil {
			base = deps.Oidc.ConsoleRedirect()
		}
		sep := "?"
		if strings.Contains(base, "?") {
			sep = "&"
		}
		loc := base
		if ssoErr != "" {
			loc += sep + "sso_error=" + url.QueryEscape(ssoErr)
		} else {
			loc += sep + "token=" + token
		}
		c.Redirect(consts.StatusFound, []byte(loc))
	}
	if req.Error != "" {
		landing("", req.Error)
		return
	}
	if deps.Oidc == nil || !deps.Oidc.Enabled() {
		c.String(consts.StatusNotFound, "OIDC 未配置")
		return
	}
	sub, username, clientID, groups, err := deps.Oidc.CompleteLogin(ctx, req.Code, req.State, oidcRedirectURI(c))
	if err != nil {
		landing("", err.Error())
		return
	}
	res, err := deps.Users.LoginOidc(ctx, sub, username, clientID)
	if err != nil {
		landing("", err.Error())
		return
	}
	if len(groups) > 0 && deps.Teams != nil { // groups→team 同步（批次一百一十七；只增不删）
		deps.Teams.SyncUserGroups(ctx, username, groups)
	}
	landing(res.Token, "")
}

// oidcRedirectURI 回调绝对地址：X-Forwarded-Proto 优先、缺省 http + 请求 Host
// （反向代理 TLS 卸载形态下由代理注入 proto；Host 必须透传）。
func oidcRedirectURI(c *app.RequestContext) string {
	scheme := strings.TrimSpace(string(c.Request.Header.Peek("X-Forwarded-Proto")))
	if scheme == "" {
		scheme = "http"
	}
	return scheme + "://" + string(c.Request.Host()) + "/api/v1/auth/oidc/callback"
}
