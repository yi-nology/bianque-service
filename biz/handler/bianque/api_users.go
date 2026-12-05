package bianque

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	assetscope "git.enjoye.top/enjoydream/bianque/biz/model/assetscope"
	auth "git.enjoye.top/enjoydream/bianque/biz/model/auth"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// users 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type usersHandlers struct{}

func (usersHandlers) ListUsers(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !requirePerm(ctx, c, bianqueauth.PermUserManage) {
		return
	}
	// 名册分面（批次四百三十八）：include_disabled=true ⇒ 含停用账号（账号生命周期
	// 管理台：看得见才能恢复）；缺省 ⇒ 只回未停用账号（团队加成员选择器的既有语义：
	// 不能把停用账号列进候选）。
	var req auth.ListUsersReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	// 服务端分页 + 关键字过滤（批次四百四十二：账号目录是企业级规模面——万级账号
	// 一次性全量返回在内存/传输/渲染三处都撑不住）。
	rows, total, err := deps.Users.ListPage(ctx, service.UserQuery{
		IncludeDisabled: req.GetIncludeDisabled(),
		Keyword:         req.GetKeyword(),
		Page:            int(req.GetPage()),
		PageSize:        int(req.GetPageSize()),
	})
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &auth.ListUsersView{Users: make([]*auth.UserSummaryView, 0, len(rows)), Total: total}
	for i := range rows {
		resp.Users = append(resp.Users, &auth.UserSummaryView{
			Username: rows[i].Username, Role: rows[i].Role,
			Disabled:    rows[i].DisabledAt != nil,
			LastLoginAt: formatOptTime(rows[i].LastLoginAt),
			CreatedAt:   formatOptTime(&rows[i].CreatedAt),
		})
	}
	mw.SuccessResp(c, resp)
}

// formatOptTime 时刻格式化（空指针=空串——「从未登录」与「零时刻」必须可区分）。
func formatOptTime(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

func (usersHandlers) SetUserRole(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermUserManage) {
		return
	}
	var req auth.SetUserRoleReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	u, err := deps.Users.SetRole(ctx, operatorOf(c), req.Username, req.Role)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &auth.SetUserRoleView{Username: u.Username, Role: u.Role})
}

func (usersHandlers) ExportUserData(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	var req auth.UserDataEraseReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	raw, err := deps.Users.ExportUserData(ctx, viewerOf(c), req.Username)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &auth.UserDataExportView{Username: req.Username, Bundle: string(raw)})
}

func (usersHandlers) EraseUserData(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermUserManage) {
		return
	}
	var req auth.UserDataEraseReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	rep, anonymized, err := deps.Users.EraseUserData(ctx, viewerOf(c), req.Username)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	var total int64
	for _, n := range rep {
		total += n
	}
	reportBuf, _ := json.Marshal(rep)
	mw.SuccessResp(c, &auth.UserDataEraseView{
		Username: req.Username, AnonymizedAs: anonymized,
		TotalRows: total, Report: string(reportBuf),
	})
}

func (usersHandlers) SetUserEnabled(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermUserManage) {
		return
	}
	var req auth.SetUserEnabledReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	u, err := deps.Users.SetEnabled(ctx, operatorOf(c), req.Username, req.GetEnabled())
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &auth.SetUserEnabledView{Username: u.Username, Enabled: req.GetEnabled()})
}

func (usersHandlers) GetUserAssetSurface(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermAssetScopeManage) {
		return
	}
	var req assetscope.UserAssetScopeReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if strings.TrimSpace(req.Username) == "" {
		codedRespOfStatus(c, 400, "缺少用户名")
		return
	}
	if deps.AssetScopes == nil {
		codedRespOfStatus(c, 503, "用户可用面服务未装配")
		return
	}
	surface, err := assetScopeSurface(ctx, req.Username)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, assetSurfaceView(req.Username, surface))
}

func (usersHandlers) SetUserAssetScope(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermAssetScopeManage) {
		return
	}
	var req assetscope.SetUserAssetScopeReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if strings.TrimSpace(req.Username) == "" {
		codedRespOfStatus(c, 400, "缺少用户名")
		return
	}
	if deps.AssetScopes == nil {
		codedRespOfStatus(c, 503, "用户可用面服务未装配")
		return
	}
	if err := deps.AssetScopes.SetForUser(ctx, operatorOf(c), req.Username, service.AssetScopeSets{
		Packs: req.Packs, Experts: req.Experts, MCPs: req.Mcps, Skills: req.Skills,
	}); err != nil {
		assetScopeErr(ctx, c, err)
		return
	}
	surface, err := assetScopeSurface(ctx, req.Username)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, assetSurfaceView(req.Username, surface))
}
