package bianque

import (
	"context"
	"time"

	auth "git.enjoye.top/enjoydream/bianque/biz/model/auth"
	common "git.enjoye.top/enjoydream/bianque/biz/model/common"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// invites 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type invitesHandlers struct{}

func (invitesHandlers) CreateInvite(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermUserManage) {
		return
	}
	inv, err := deps.Users.CreateInvite(ctx, viewerOf(c).Identity)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, toInviteView(inv))
}

func (invitesHandlers) ListInvites(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermUserManage) {
		return
	}
	rows, err := deps.Users.ListInvites(ctx, 50)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &auth.InviteListView{Items: make([]*auth.InviteCodeView, 0, len(rows))}
	for i := range rows {
		resp.Items = append(resp.Items, toInviteView(&rows[i]))
	}
	mw.SuccessResp(c, resp)
}

func (invitesHandlers) RevokeInvite(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermUserManage) {
		return
	}
	var req auth.RevokeInviteReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if err := deps.Users.RevokeInvite(ctx, req.Code, operatorOf(c)); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, new(common.EmptyResp))
}

// toInviteView 邀请码行 → 视图（时间零值不外发）。
func toInviteView(inv *model.InviteCode) *auth.InviteCodeView {
	v := &auth.InviteCodeView{Code: inv.Code, CreatedBy: inv.CreatedBy, UsedBy: inv.UsedBy}
	if !inv.CreatedAt.IsZero() {
		v.CreatedAt = inv.CreatedAt.Format(time.RFC3339)
	}
	if inv.UsedAt != nil {
		v.UsedAt = inv.UsedAt.Format(time.RFC3339)
	}
	if inv.RevokedAt != nil {
		v.RevokedAt = inv.RevokedAt.Format(time.RFC3339)
	}
	return v
}
