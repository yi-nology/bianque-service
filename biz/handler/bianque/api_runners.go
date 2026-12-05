package bianque

import (
	"context"

	common "git.enjoye.top/enjoydream/bianque/biz/model/common"
	runner "git.enjoye.top/enjoydream/bianque/biz/model/runner"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// runners 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type runnersHandlers struct{}

func (runnersHandlers) ListRunners(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermRunnerManage) {
		return
	}
	views, err := deps.Runners.List(ctx, viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	out := &runner.RunnerList{Items: make([]*runner.RunnerView, 0, len(views))}
	for i := range views {
		out.Items = append(out.Items, toRunnerView(views[i]))
	}
	mw.SuccessResp(c, out)
}

func (runnersHandlers) CreateRunner(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermRunnerManage) {
		return
	}
	var req runner.CreateRunnerReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	in := service.RunnerCreateInput{Name: req.Name}
	if req.Kind != nil {
		in.Kind = *req.Kind
	}
	if req.Owner != nil {
		in.Owner = *req.Owner
	}
	if req.TeamID != nil {
		in.TeamID = *req.TeamID
	}
	if req.ConcurrencyLimit != nil {
		in.ConcurrencyLimit = int(*req.ConcurrencyLimit)
	}
	if req.AutoAssign != nil {
		in.AutoAssign = *req.AutoAssign
	}
	v, token, err := deps.Runners.Create(ctx, viewerOf(c), in)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &runner.CreateRunnerResp{Runner: toRunnerView(v), Token: token})
}

func (runnersHandlers) UpdateRunner(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermRunnerManage) {
		return
	}
	var req runner.UpdateRunnerReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	in := service.RunnerUpdateInput{Name: req.Name, AutoAssign: req.AutoAssign, Enabled: req.Enabled}
	if req.ConcurrencyLimit != nil {
		n := int(*req.ConcurrencyLimit)
		in.ConcurrencyLimit = &n
	}
	v, err := deps.Runners.Update(ctx, uint64(req.RunnerID), viewerOf(c), in)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, toRunnerView(v))
}

func (runnersHandlers) DeleteRunner(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermRunnerManage) {
		return
	}
	var req runner.DeleteRunnerReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if err := deps.Runners.Delete(ctx, uint64(req.RunnerID), viewerOf(c)); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, new(common.EmptyResp))
}
