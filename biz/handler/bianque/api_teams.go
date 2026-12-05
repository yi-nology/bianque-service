package bianque

import (
	"context"

	common "git.enjoye.top/enjoydream/bianque/biz/model/common"
	team "git.enjoye.top/enjoydream/bianque/biz/model/team"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
	ekiterrors "github.com/oekit/pkg/errors"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// teams 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type teamsHandlers struct{}

// teamViewOf 名册行 → 视图（成员名平铺）。
func teamViewOf(t *service.TeamWithMembers) *team.TeamView {
	v := &team.TeamView{
		Slug: t.Slug, Name: t.Name, CreatedBy: t.CreatedBy,
		CreatedAt: isoTime(t.CreatedAt), Members: t.Members,
		Owners: t.Owners, Instruction: optStr(t.Instruction),
	}
	for _, m := range t.Members { // 逐人角色行（批次二百四十五；与 members 平铺同序）
		role := t.Roles[m]
		if role == "" {
			role = model.TeamRoleMember
		}
		v.MemberRows = append(v.MemberRows, &team.TeamMemberRowView{Username: m, Role: role})
	}
	return v
}

// requireTeamAdmin 成员管理守卫（批次二百四十五角色细化）：全局 admin、本队团队长
// 或本队团队管理员（admin 角色行）可管成员；authn 关闭放行（特权视图同款回退）。
// 角色变更/转让/删队仍走 requireTeamManager（owner 档）。
func requireTeamAdmin(ctx context.Context, c *app.RequestContext, teamSlug string) bool {
	v := viewerOf(c)
	if deps.Authn == nil || !deps.Authn.Enabled() {
		return true
	}
	if v.Admin() {
		return true
	}
	if v.LoggedIn() && (deps.Teams.IsOwner(ctx, teamSlug, v.Identity) || deps.Teams.IsTeamAdmin(ctx, teamSlug, v.Identity)) {
		return true
	}
	failCoded(ctx, c, ekiterrors.NewForbiddenError("仅管理员、团队长或团队管理员可管理该团队成员"))
	return false
}

// requireTeamManager 团队管理守卫（批次一百一十四）：admin 恒可；团队长（owner）可管
// 本队；authn 关闭放行（requireAdmin 关闭态同款回退）。非 admin 且非 owner 403。
func requireTeamManager(ctx context.Context, c *app.RequestContext, teamSlug string) bool {
	v := viewerOf(c)
	if deps.Authn == nil || !deps.Authn.Enabled() {
		return true
	}
	if v.Admin() {
		return true
	}
	if v.LoggedIn() && deps.Teams.IsOwner(ctx, teamSlug, v.Identity) {
		return true
	}
	failCoded(ctx, c, ekiterrors.NewForbiddenError("仅管理员或团队长可管理该团队"))
	return false
}

func (teamsHandlers) ListTeams(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermTeamRead) {
		return
	}
	rows, err := deps.Teams.List(ctx)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	items := make([]*team.TeamView, 0, len(rows))
	for i := range rows {
		items = append(items, teamViewOf(&rows[i]))
	}
	mw.SuccessResp(c, &team.TeamList{Items: items})
}

func (teamsHandlers) CreateTeam(ctx context.Context, c *app.RequestContext) {
	// 批次四百三十八：建团接能力矩阵（PermTeamManage = 建团档位）。
	// ⚠️ **矩阵按现实登记**：建团此前是 requireLogin（登录档即可建团），不是 admin
	// 专属 ⇒ 矩阵把该能力授予 admin|user（**零行为变更**），而不是照着旧注释写成
	// admin-only（那会让矩阵与实现再次分家）。队内成员增删改仍是队内角色维度
	// （TeamSvc 归属判定），与本矩阵正交。
	if !requirePerm(ctx, c, bianqueauth.PermTeamManage) {
		return
	}
	var req team.CreateTeamReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	t, err := deps.Teams.Create(ctx, req.Slug, req.Name, operatorOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, teamViewOf(&service.TeamWithMembers{Team: *t, Members: []string{}}))
}

func (teamsHandlers) UpdateTeam(ctx context.Context, c *app.RequestContext) {
	var req team.UpdateTeamReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if !requireTeamManager(ctx, c, req.Slug) {
		return
	}
	if _, err := deps.Teams.Update(ctx, req.Slug, req.GetName(), req.Instruction, operatorOf(c)); err != nil {
		failCoded(ctx, c, err)
		return
	}
	row, gerr := deps.Teams.GetWithMembers(ctx, req.Slug)
	if gerr != nil {
		failCoded(ctx, c, gerr)
		return
	}
	mw.SuccessResp(c, teamViewOf(row))
}

func (teamsHandlers) DeleteTeam(ctx context.Context, c *app.RequestContext) {
	var req team.TeamSlugReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !requireTeamManager(ctx, c, req.Slug) {
		return
	}
	if err := deps.Teams.Delete(ctx, req.Slug, operatorOf(c)); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &common.EmptyResp{})
}

func (teamsHandlers) AddTeamMember(ctx context.Context, c *app.RequestContext) {
	var req team.TeamMemberReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	// 入队即定档的守卫分档（批次二百四十九）：提拔团队管理员（role=admin）=owner 档
	//（requireTeamManager，与角色变更同口径）；团队管理员加人只能 member 档。
	reqRole := req.GetRole()
	if reqRole == "" {
		reqRole = model.TeamRoleMember
	}
	if reqRole == model.TeamRoleAdmin {
		if !requireTeamManager(ctx, c, req.Slug) {
			return
		}
	} else if !requireTeamAdmin(ctx, c, req.Slug) {
		return
	}
	if err := deps.Teams.AddMember(ctx, req.Slug, req.Username, reqRole, operatorOf(c)); err != nil {
		failCoded(ctx, c, err)
		return
	}
	row, gerr := deps.Teams.GetWithMembers(ctx, req.Slug)
	if gerr != nil {
		failCoded(ctx, c, gerr)
		return
	}
	mw.SuccessResp(c, teamViewOf(row))
}

func (teamsHandlers) RemoveTeamMember(ctx context.Context, c *app.RequestContext) {
	var req team.TeamMemberReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if !requireTeamAdmin(ctx, c, req.Slug) {
		return
	}
	if err := deps.Teams.RemoveMember(ctx, req.Slug, req.Username, operatorOf(c)); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &common.EmptyResp{})
}

func (teamsHandlers) MyTeams(ctx context.Context, c *app.RequestContext) {
	v := viewerOf(c)
	slugs := deps.Teams.MySlugs(ctx, v.Identity) // 成员行 ∪ 自建队（批次二百四十七）
	if slugs == nil {
		slugs = []string{}
	}
	mw.SuccessResp(c, &team.MyTeamsView{Slugs: slugs})
}

func (teamsHandlers) GetTeam(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	var req team.TeamSlugReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	v := viewerOf(c)
	if !v.Admin() && !deps.Teams.IsMember(ctx, req.Slug, v.Identity) && !deps.Teams.IsOwner(ctx, req.Slug, v.Identity) {
		failCoded(ctx, c, ekiterrors.NewForbiddenError("仅团队成员可查看该团队"))
		return
	}
	row, gerr := deps.Teams.GetWithMembers(ctx, req.Slug)
	if gerr != nil {
		failCoded(ctx, c, gerr)
		return
	}
	mw.SuccessResp(c, teamViewOf(row))
}

func (teamsHandlers) TransferOwnership(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	var req team.TransferOwnershipReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	// 守卫在 service 层（admin 恒可/现任团队长；authn 关闭走特权视图升格）。
	if err := deps.Teams.TransferOwnership(ctx, req.Slug, req.Username, entryViewerOf(c)); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &common.EmptyResp{})
}

func (teamsHandlers) SetTeamMemberRole(ctx context.Context, c *app.RequestContext) {
	var req team.ChangeTeamMemberRoleReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !requireTeamManager(ctx, c, req.Slug) {
		return
	}
	if err := deps.Teams.SetMemberRole(ctx, req.Slug, req.Username, req.Role, operatorOf(c)); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &team.ChangeTeamMemberRoleView{Username: req.Username, Role: req.Role})
}
