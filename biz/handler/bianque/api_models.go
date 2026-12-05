package bianque

import (
	"context"

	session "git.enjoye.top/enjoydream/bianque/biz/model/session"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
)

// models 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type modelsHandlers struct{}

func (modelsHandlers) ListModels(ctx context.Context, c *app.RequestContext) {
	var req session.ListModelsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if blockedShareReader(ctx, c) {
		return
	}
	viewer := viewerOf(c)
	resp := &session.ModelsView{Items: []*session.ModelOptionView{}}
	if !viewer.LoggedIn() {
		resp.AnonLocked = true
		mw.SuccessResp(c, resp)
		return
	}
	for _, o := range deps.Settings.PublicModelOptions() {
		resp.Items = append(resp.Items, &session.ModelOptionView{Name: o.Name, Model: o.Model})
	}
	for _, o := range deps.Credentials.LLMCredentialOptions(ctx, viewer) {
		resp.Items = append(resp.Items, &session.ModelOptionView{Name: o.Name, Model: o.Model})
	}
	mw.SuccessResp(c, resp)
}
