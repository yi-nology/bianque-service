// 项目空间 handler（0.23 LoopForge Project 对齐 MVP）：列表/创建/更新/删除。
// 登录用户可见范围由服务层收敛（creator + 团队共享；admin 全量）；写面仅创建者/admin。
package bianque

import (
	"context"
	"time"

	project "git.enjoye.top/enjoydream/bianque/biz/model/project"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

type projectHandlers struct{}

func projectViewOf(p *model.Project) *project.ProjectView {
	return &project.ProjectView{
		ID: p.ID, Name: p.Name, Description: p.Description, Color: p.Color,
		TeamID: p.TeamID, Creator: p.Creator,
		CreatedAt: p.CreatedAt.Format(time.RFC3339), UpdatedAt: p.UpdatedAt.Format(time.RFC3339),
	}
}

func (projectHandlers) ListProjects(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	if deps.Projects == nil {
		codedRespOfStatus(c, 503, "项目空间面未装配")
		return
	}
	rows, err := deps.Projects.List(ctx, viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	out := &project.ProjectListView{Items: make([]*project.ProjectView, 0, len(rows))}
	for i := range rows {
		out.Items = append(out.Items, projectViewOf(&rows[i]))
	}
	mw.SuccessResp(c, out)
}

func (projectHandlers) CreateProject(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	var req project.CreateProjectReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if deps.Projects == nil {
		codedRespOfStatus(c, 503, "项目空间面未装配")
		return
	}
	row, err := deps.Projects.Create(ctx, req.Name, req.Description, req.Color, req.TeamSlug, viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, projectViewOf(row))
}

func (projectHandlers) UpdateProject(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	var req project.UpdateProjectReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if deps.Projects == nil {
		codedRespOfStatus(c, 503, "项目空间面未装配")
		return
	}
	row, err := deps.Projects.Update(ctx, req.ID, req.Name, req.Description, req.Color, viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, projectViewOf(row))
}

func (projectHandlers) DeleteProject(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	var req project.DeleteProjectReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	if deps.Projects == nil {
		codedRespOfStatus(c, 503, "项目空间面未装配")
		return
	}
	unassigned, err := deps.Projects.Delete(ctx, req.ID, viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &project.DeleteProjectView{ID: req.ID, UnassignedSessions: unassigned})
}
