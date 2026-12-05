package bianque

import (
	"context"

	session "git.enjoye.top/enjoydream/bianque/biz/model/session"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
)

// shares 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type sharesHandlers struct{}

func (sharesHandlers) ResolveSessionShare(ctx context.Context, c *app.RequestContext) {
	var req session.ShareResolveReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	sid, shareToken, err := deps.Sessions.ResolveShare(ctx, req.Token)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &session.ShareResolveView{Token: req.Token, SessionID: sid, ShareToken: shareToken})
}
