package bianque

import (
	"context"

	asset "git.enjoye.top/enjoydream/bianque/biz/model/asset"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
)

// assets 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type assetsHandlers struct{}

func (assetsHandlers) NlAssetDraft(ctx context.Context, c *app.RequestContext) {
	// 与 chains/credentials/automations 的 nl-draft 同权 requireLogin——草稿不落库但
	// 消耗 LLM 调用，匿名面不开；落盘走各类型自己的创建接口（各自的权限面与管理动作）。
	if !requireLogin(ctx, c) {
		return
	}
	var req asset.AssetNlDraftReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	d, err := deps.Assets.NlDraft(ctx, req.Text, req.Type, req.Pack)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &asset.AssetNlDraftView{
		Ok: d.OK, Type: d.Type, Name: d.Name, Pack: d.Pack,
		Content: d.Content, Prompt: d.Prompt, SpecYaml: d.SpecYAML,
		Issues: d.Issues, Message: d.Message,
	})
}
