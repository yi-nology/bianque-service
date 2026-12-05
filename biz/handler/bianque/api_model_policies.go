package bianque

import (
	"context"

	settings "git.enjoye.top/enjoydream/bianque/biz/model/settings"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// model_policies 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type model_policiesHandlers struct{}

// policySetOf IDL 视图 → 服务入参。
func policySetOf(v *settings.ModelPolicySetView) service.ModelPolicySet {
	return service.ModelPolicySet{Fast: v.Fast, Deep: v.Deep, Judge: v.Judge}
}

func policyViewOf(set service.ModelPolicySet) *settings.ModelPolicySetView {
	return &settings.ModelPolicySetView{Fast: set.Fast, Deep: set.Deep, Judge: set.Judge}
}

func (model_policiesHandlers) GetModelPolicies(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermSettingsRead) {
		return
	}
	set, err := deps.Settings.GetModelPolicies(ctx)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &settings.GetModelPoliciesView{Policies: policyViewOf(set)})
}

func (model_policiesHandlers) UpdateModelPolicies(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermSettingsWrite) {
		return
	}
	var req settings.UpdateModelPoliciesReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	set, err := deps.Settings.UpdateModelPolicies(ctx, policySetOf(req.Policies), operatorOf(c), clientIP(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &settings.UpdateModelPoliciesView{Policies: policyViewOf(set)})
}
