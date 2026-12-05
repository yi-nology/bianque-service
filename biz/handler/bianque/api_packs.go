package bianque

import (
	"context"

	asset "git.enjoye.top/enjoydream/bianque/biz/model/asset"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
)

// packs 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type packsHandlers struct{}

func (packsHandlers) CreatePack(ctx context.Context, c *app.RequestContext) {
	// 权限面：领域包是**独立资产类型**（内容单源在 hub 仓，专家只是包里的成员）⇒
	// 独立权限档 pack.manage，不与专家面塌缩。
	if !requirePerm(ctx, c, bianqueauth.PermPackManage) {
		return
	}
	var req asset.CreatePackReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	operator := operatorOf(c)
	path, err := deps.Inventory.CreatePack(req.Name, req.Content, operator)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &asset.CreatePackView{Name: req.Name, Path: path})
}
