// 助手个人偏好 handler（0.20 LoopForge「AI 助手设置」对齐）：
// 登录用户自助读写：新会话缺省值（规则/思考档/策略档）+ 消息发送方式（steer_on_send）。
package bianque

import (
	"context"

	auth "git.enjoye.top/enjoydream/bianque/biz/model/auth"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	"git.enjoye.top/enjoydream/bianque/internal/service/pref"
)

func prefViewOf(p pref.Pref) *auth.UserPrefView {
	return &auth.UserPrefView{
		CustomRules: p.CustomRules, Thinking: p.Thinking, PolicyMode: p.PolicyMode,
		SteerOnSend: p.SteerOnSend,
	}
}

func (authHandlers) GetMyPreferences(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	if deps.Prefs == nil {
		codedRespOfStatus(c, 503, "助手偏好面未装配")
		return
	}
	p, err := deps.Prefs.Get(ctx, viewerOf(c).Identity)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, prefViewOf(p))
}

func (authHandlers) UpdateMyPreferences(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	var req auth.UpdateUserPrefReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if deps.Prefs == nil {
		codedRespOfStatus(c, 503, "助手偏好面未装配")
		return
	}
	p, err := deps.Prefs.Save(ctx, viewerOf(c).Identity, pref.Pref{
		CustomRules: req.CustomRules, Thinking: req.Thinking, PolicyMode: req.PolicyMode,
		SteerOnSend: req.SteerOnSend,
	})
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &auth.UpdateUserPrefView{Pref: prefViewOf(p)})
}
