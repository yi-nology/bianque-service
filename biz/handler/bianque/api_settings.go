package bianque

import (
	"context"

	settings "git.enjoye.top/enjoydream/bianque/biz/model/settings"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// settings 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type settingsHandlers struct{}

func (settingsHandlers) GetLLMSettings(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermSettingsRead) {
		return
	}
	v, err := deps.Settings.GetLLM(ctx)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, toLLMSettingsView(v))
}

func (settingsHandlers) UpdateLLMSettings(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermSettingsWrite) {
		return
	}
	var req settings.UpdateLLMSettingsReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	in := service.UpdateLLMReq{
		Roles:      service.LLMRoles{Fast: req.Roles.Fast, Deep: req.Roles.Deep, Judge: req.Roles.Judge},
		Pricing:    map[string]service.ModelPrice{},
		PricingSet: req.PricingSet,
		Operator:   operatorOf(c), OperatorIP: clientIP(c), // 审计归因（批次二百六十六）
	}
	for name, e := range req.Pricing {
		in.Pricing[name] = service.ModelPrice{InputPerM: e.InputPerM, OutputPerM: e.OutputPerM}
	}
	for _, p := range req.Profiles {
		in.Profiles = append(in.Profiles, service.UpdateProfileReq{
			Name: p.Name, BaseURL: p.BaseURL, APIKeyEnv: p.APIKeyEnv, Model: p.Model,
			FallbackModel: p.FallbackModel, TimeoutSeconds: int(p.TimeoutSeconds),
			ContextTokens: int(p.ContextTokens), MaxOutputTokens: int(p.MaxOutputTokens),
			APIKey: p.APIKey, RevokeKey: p.RevokeKey,
		})
	}
	v, err := deps.Settings.UpdateLLM(ctx, in)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &settings.UpdateLLMSettingsView{Settings: toLLMSettingsView(v)})
}

func (settingsHandlers) TestLLMSettings(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermSettingsWrite) {
		return
	}
	var req settings.TestLLMReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	v, err := deps.Settings.TestLLM(ctx, service.TestLLMReq{
		BaseURL: req.BaseURL, Model: req.Model, APIKey: req.APIKey, TimeoutSeconds: int(req.TimeoutSeconds),
	})
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &settings.TestLLMView{
		Ok: v.OK, LatencyMs: v.LatencyMS, Reply: v.Reply, Error: v.Error, KeySource: v.KeySource,
	})
}

// toLLMSettingsView 服务视图 → 线缆视图（档案一一对应，密钥只出掩码）。
func toLLMSettingsView(v *service.LLMSettings) *settings.LLMSettingsView {
	out := &settings.LLMSettingsView{
		Mock: v.Mock, Overridden: v.Overridden,
		Roles:   &settings.LLMRolesView{Fast: v.Roles.Fast, Deep: v.Roles.Deep, Judge: v.Roles.Judge},
		Pricing: map[string]*settings.PricingEntry{},
	}
	for name, e := range v.Pricing {
		out.Pricing[name] = &settings.PricingEntry{InputPerM: e.InputPerM, OutputPerM: e.OutputPerM}
	}
	for _, p := range v.Profiles {
		out.Profiles = append(out.Profiles, &settings.LLMProfileView{
			Name: p.Name, BaseURL: p.BaseURL, APIKeyEnv: p.APIKeyEnv, Model: p.Model,
			FallbackModel: p.FallbackModel, TimeoutSeconds: int32(p.TimeoutSeconds),
			ContextTokens: int32(p.ContextTokens), MaxOutputTokens: int32(p.MaxOutputTokens),
			APIKeySet: p.APIKeySet, APIKeyMasked: p.APIKeyMasked,
			APIKeyEnvSet: p.APIKeyEnvSet, APIKeySource: p.APIKeySource,
		})
	}
	return out
}

func (settingsHandlers) GetGovernanceSettings(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermSettingsRead) {
		return
	}
	v, err := deps.Settings.GetGovernance(ctx)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, toGovernanceView(v))
}

func (settingsHandlers) UpdateGovernanceSettings(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermSettingsWrite) {
		return
	}
	var req settings.UpdateGovernanceSettingsReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	v, err := deps.Settings.UpdateGovernance(ctx, service.UpdateGovReq{
		// 三态透传（批次四百七十一）：wire optional 指针原样映射——nil=缺席⇒回落
		// 文件基座，显式 0/空串/false=该值本身。不得取默认值折算（旧契约「0=回落」
		// 是死条文且会抹掉 session_timeout=0 的「关闭墙钟」语义）。
		ApprovalTimeoutMinutes:  govInt(req.ApprovalTimeoutMinutes),
		RequireSeparateApprover: req.RequireSeparateApprover,
		FastTrackEnabled:        req.FastTrackEnabled,
		FastTrackTimeoutMinutes: govInt(req.FastTrackTimeoutMinutes),
		FastTrackMaxRisk:        govInt(req.FastTrackMaxRisk),
		ChainAllowExecute:       req.ChainAllowExecute,
		JudgeEnabled:            req.JudgeEnabled,
		NotifyURL:               req.NotifyURL,
		NotifyChannel:           req.NotifyChannel,
		NotifyBaseURL:           req.NotifyBaseURL,
		SessionReports:          req.SessionReports,
		SessionTimeoutMinutes:   govInt(req.SessionTimeoutMinutes),
		StepTimeoutSeconds:      govInt(req.StepTimeoutSeconds),
		SemanticEnabled:         req.SemanticEnabled,
		SemanticMinScore:        req.SemanticMinScore,
		WebsearchBaseURL:        req.WebsearchBaseURL,
		WebsearchTopK:           govInt(req.WebsearchTopK),
		Operator:                operatorOf(c), OperatorIP: clientIP(c), // 审计归因（批次二百六十六）
	})
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &settings.UpdateGovernanceSettingsView{Settings: toGovernanceView(v)})
}

// govInt wire 可选整数（*int32）→ 服务层可选整数（*int），三态原样透传。
func govInt(v *int32) *int {
	if v == nil {
		return nil
	}
	x := int(*v)
	return &x
}

// toGovernanceView 服务视图 → 线缆视图。
func toGovernanceView(v *service.GovSettings) *settings.GovernanceSettingsView {
	return &settings.GovernanceSettingsView{
		ApprovalTimeoutMinutes:  int32(v.ApprovalTimeoutMinutes),
		RequireSeparateApprover: v.RequireSeparateApprover,
		FastTrackEnabled:        v.FastTrackEnabled,
		FastTrackTimeoutMinutes: int32(v.FastTrackTimeoutMinutes),
		FastTrackMaxRisk:        int32(v.FastTrackMaxRisk),
		ChainAllowExecute:       v.ChainAllowExecute,
		JudgeEnabled:            v.JudgeEnabled,
		NotifyURL:               v.NotifyURL,
		NotifyChannel:           v.NotifyChannel,
		NotifyBaseURL:           v.NotifyBaseURL,
		SessionReports:          v.SessionReports,
		SessionTimeoutMinutes:   int32(v.SessionTimeoutMinutes),
		StepTimeoutSeconds:      int32(v.StepTimeoutSeconds),
		SemanticEnabled:         v.SemanticEnabled,
		SemanticMinScore:        v.SemanticMinScore,
		WebsearchBaseURL:        v.WebsearchBaseURL,
		WebsearchTopK:           int32(v.WebsearchTopK),
		Overridden:              v.Overridden,
		OverriddenFields:        v.OverriddenFields,
	}
}
