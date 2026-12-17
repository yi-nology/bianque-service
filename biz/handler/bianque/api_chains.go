package bianque

import (
	"context"
	"strings"
	"time"

	chain "git.enjoye.top/enjoydream/bianque/biz/model/chain"
	common "git.enjoye.top/enjoydream/bianque/biz/model/common"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
	ekiterrors "github.com/oekit/pkg/errors"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// chains 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type chainsHandlers struct{}

// chainManageGuard 链模板写守卫（批次一百一十六）：全局链仅 admin；团队链=本队成员
// （admin 恒可）。tpl 由调用方取好。
func chainManageGuard(ctx context.Context, c *app.RequestContext, tpl *model.ChainTemplate) bool {
	v := entryViewerOf(c) // authn 关闭升格 admin（受信网络模式现状零漂移）
	if v.Admin() {
		return true
	}
	if tpl.TeamID != "" && deps.Teams.IsMember(ctx, tpl.TeamID, v.Identity) {
		return true
	}
	failCoded(ctx, c, ekiterrors.NewForbiddenError("仅管理员或本队成员可管理该链"))
	return false
}

func (chainsHandlers) ListChains(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	list, err := deps.Chains.List(ctx, viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &chain.ListChainsView{Chains: toChainViews(list)})
}

func (chainsHandlers) CreateChain(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	var req chain.CreateChainReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	// 团队作用域守卫（批次一百一十六，拍板「链=资产」）：admin 任意含全局；成员须挂
	// 本队（团队须存在）；全局链仅 admin。
	v := entryViewerOf(c) // authn 关闭升格 admin（受信网络模式现状零漂移）
	teamID := req.GetTeamID()
	if teamID != "" {
		if _, err := deps.Teams.Get(ctx, teamID); err != nil {
			failCoded(ctx, c, ekiterrors.NewBadRequestError("团队不存在: "+teamID))
			return
		}
		if !v.Admin() && !deps.Teams.IsMember(ctx, teamID, v.Identity) {
			failCoded(ctx, c, ekiterrors.NewForbiddenError("非团队成员不可挂团队 "+teamID))
			return
		}
	} else if !v.Admin() {
		failCoded(ctx, c, ekiterrors.NewForbiddenError("全局链仅管理员可建；团队链须挂本队"))
		return
	}
	tpl, err := deps.Chains.Create(ctx, req.Slug, req.Name, req.Description, req.SpecYaml,
		operatorOf(c), teamID)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &chain.CreateChainView{Chain: toChainView(tpl)})
}

func (chainsHandlers) UpdateChain(ctx context.Context, c *app.RequestContext) {
	var req chain.UpdateChainReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	tpl0, err0 := deps.Chains.GetByID(ctx, req.ChainID)
	if err0 != nil {
		failCoded(ctx, c, err0)
		return
	}
	if !chainManageGuard(ctx, c, tpl0) {
		return
	}
	tpl, err := deps.Chains.Update(ctx, req.ChainID, req.Name, req.Description, req.SpecYaml)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, toChainView(tpl))
}

func (chainsHandlers) GetChain(ctx context.Context, c *app.RequestContext) {
	var req chain.GetChainReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	// 分享 token 不配读链模板（批次一百六十）：spec 含命令/主机语义，与 ListChains
	// 的 requireLogin 档位对齐。
	if blockedShareReader(ctx, c) {
		return
	}
	tpl, err := deps.Chains.Get(ctx, req.ChainID)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	// 团队链读守卫（批次二百四十一）：全局链维持登录可读（ListChains 同档）；团队链
	// admin 或本队成员——与派发闸同语义，异队不泄露 spec 原文（命令/主机语义敏感）。
	v := entryViewerOf(c)
	if tpl.TeamID != "" && !v.Admin() && (deps.Teams == nil || !deps.Teams.IsMember(ctx, tpl.TeamID, v.Identity)) {
		codedRespOfStatus(c, 403, "团队工作流仅本队成员可读")
		return
	}
	mw.SuccessResp(c, toChainView(tpl))
}

func (chainsHandlers) SetChainEnabled(ctx context.Context, c *app.RequestContext) {
	var req chain.SetChainEnabledReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	tpl0, err0 := deps.Chains.GetByID(ctx, req.ChainID)
	if err0 != nil {
		failCoded(ctx, c, err0)
		return
	}
	if !chainManageGuard(ctx, c, tpl0) {
		return
	}
	tpl, err := deps.Chains.SetEnabled(ctx, req.ChainID, req.Enabled)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, toChainView(tpl))
}

func (chainsHandlers) DeleteChain(ctx context.Context, c *app.RequestContext) {
	var req chain.ChainIDReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	tpl0, err0 := deps.Chains.GetByID(ctx, req.ChainID)
	if err0 != nil {
		failCoded(ctx, c, err0)
		return
	}
	if !chainManageGuard(ctx, c, tpl0) {
		return
	}
	if err := deps.Chains.Delete(ctx, req.ChainID); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &common.EmptyResp{})
}

func (chainsHandlers) RunChain(ctx context.Context, c *app.RequestContext) {
	var req chain.RunChainReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	// 包声明链不入 bq_chain_template（取行 notfound）——跳过团队守卫回落原语义
	//（authn 关=放行；authn 开=admin，批次一百一十六实弹：P7 包链直派被 404 打死）。
	if tpl0, err0 := deps.Chains.GetByID(ctx, req.ChainID); err0 == nil {
		if !chainManageGuard(ctx, c, tpl0) {
			return
		}
	} else if !entryViewerOf(c).Admin() {
		failCoded(ctx, c, err0)
		return
	}

	sess, err := deps.Chains.Run(ctx, req.ChainID, req.Input, req.Host,
		c.GetString(bianqueauth.OperatorContextKey))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &chain.RunChainView{SessionID: sess.SessionID})
}

func (chainsHandlers) ListChainRuns(ctx context.Context, c *app.RequestContext) {
	// 登录闸（2026-10-23 安全评测补）：本端点此前**零守卫**——路由中间件是空壳
	// （_listchainrunsMw 返回 nil），handler 体内也没有任何校验 ⇒ 任意登录用户
	// 读到全平台链运行历史（他人 session_id/host/token 用量/成本/用户名）。
	if !requireLogin(ctx, c) {
		return
	}
	var req chain.ChainRunsReq
	if err := c.BindAndValidate(&req); err != nil {
		codedRespOfStatus(c, 400, "请求参数非法: "+err.Error())
		return
	}
	limit := 20
	if req.Limit > 0 {
		limit = int(req.Limit)
	}
	offset := 0
	if req.Offset > 0 {
		offset = int(req.Offset)
	}
	// slug 缺省（optional，批次一百七十四）=全工作流运行统一视图（服务端跳过 pinned_expert 过滤）。
	slug := ""
	if req.Slug != nil {
		slug = *req.Slug
	}
	status := ""
	if req.Status != nil {
		status = strings.TrimSpace(*req.Status)
	}
	q := ""
	if req.Q != nil {
		q = strings.TrimSpace(*req.Q)
	}
	rows, total, counts, err := deps.Chains.ChainRuns(ctx, viewerOf(c), slug, status, q, limit, offset)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &chain.ChainRunsView{
		Runs:         make([]*chain.ChainRunView, 0, len(rows)),
		Total:        total,
		StatusCounts: counts,
	}
	for i := range rows {
		r := &rows[i]
		resp.Runs = append(resp.Runs, &chain.ChainRunView{
			SessionID: r.SessionID, CaseID: r.CaseID, Status: r.Status, Title: r.Title, Host: r.Host,
			PromptTokens: r.PromptTokens, CompletionTokens: r.CompletionTokens, LlmCalls: r.LLMCalls,
			CostUsd: r.CostUSD, UpdatedAt: r.UpdatedAt.Format(time.RFC3339), PinnedExpert: r.PinnedExpert, Source: r.Creator,
			CostUnpricedCalls: optInt64(r.CostUnpricedCalls),
			CostStatus:        optStr(costStatusOf(r.LLMCalls, r.CostUnpricedCalls, r.CostUSD)),
		})
	}
	mw.SuccessResp(c, resp)
}

func (chainsHandlers) MigrateChain(ctx context.Context, c *app.RequestContext) {
	var req chain.ChainMigrateReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	specYAML, issues := deps.Chains.MigrateSpec(req.Slug, req.SpecYaml)
	mw.SuccessResp(c, &chain.ChainMigrateView{
		Migrated: len(issues) == 0,
		SpecYaml: specYAML,
		Issues:   issues,
	})
}

func (chainsHandlers) ValidateChainSpec(ctx context.Context, c *app.RequestContext) {
	var req chain.ChainValidateReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	ok, outline, issues := deps.Chains.PreviewSpec(req.Slug, req.SpecYaml)
	mw.SuccessResp(c, &chain.ChainValidateView{Ok: ok, Outline: outline, Issues: issues})
}

func (chainsHandlers) GetChainVarKeys(ctx context.Context, c *app.RequestContext) {
	view := deps.Chains.VarKeys()
	mw.SuccessResp(c, &chain.ChainVarKeysView{
		NodeKeys: view.NodeKeys,
		SysVars:  view.SysVars,
	})
}

func (chainsHandlers) GetChainDef(ctx context.Context, c *app.RequestContext) {
	var req chain.ChainDefGetReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	// 分享 token 不配读链定义（批次一百六十）：同 GetChain 档位。
	if blockedShareReader(ctx, c) {
		return
	}
	specYAML, err := deps.Chains.PackDefYAML(req.Slug)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &chain.ChainDefGetView{Slug: req.Slug, SpecYaml: specYAML})
}

func (chainsHandlers) GetChainAlertRoutes(ctx context.Context, c *app.RequestContext) {
	// 分享 token 不配读告警路由映射（批次一百六十）。
	if blockedShareReader(ctx, c) {
		return
	}
	routes, err := deps.Chains.AlertRoutes(ctx, viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	out := make([]*chain.ChainAlertRouteView, 0, len(routes))
	for _, r := range routes {
		out = append(out, &chain.ChainAlertRouteView{
			Severity: r.Severity, Source: r.Source, Labels: r.Labels, Chain: r.Chain, Status: r.Status,
		})
	}
	mw.SuccessResp(c, &chain.ChainAlertRoutesView{Routes: out})
}

func (chainsHandlers) ProbeChainNode(ctx context.Context, c *app.RequestContext) {
	// admin 闸（批次一百六十）：试调=对任意已注册 MCP 工具在任意 host 发起真实执行
	// 并取回输出，与 hosts/probe 同保护水平——此前两层（handler/svc）均无角色校验，
	// 任意 JWT（含分享 token）可驱动工具执行。
	if !requirePerm(ctx, c, bianqueauth.PermProbeExecute) {
		return
	}
	var req chain.ChainNodeProbeReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	out, err := deps.Chains.ToolProbe(ctx, req.Tool, req.ArgsJSON, req.Host, operatorOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &chain.ChainNodeProbeView{Output: out})
}

func (chainsHandlers) NlChainDraft(ctx context.Context, c *app.RequestContext) {
	// 与 CreateChain 同权 requireLogin（草稿不落库但消耗 LLM 调用）。
	if !requireLogin(ctx, c) {
		return
	}
	var req chain.ChainNlDraftReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	// 编辑态 AI 修改（LoopForge designer AI 编排对齐）：base_yaml 非空=基于现有工作流修改，
	// 输出完整修改稿并过同一套 ValidateSpec；不做同名查重（保持原 slug）。
	if req.BaseYaml != nil && strings.TrimSpace(*req.BaseYaml) != "" {
		d, err := deps.Chains.NlDraftModify(ctx, req.Text, *req.BaseYaml)
		if err != nil {
			failCoded(ctx, c, err)
			return
		}
		mw.SuccessResp(c, &chain.ChainNlDraftView{Ok: d.OK, SpecYaml: d.SpecYAML, Issues: d.Issues, Message: d.Message})
		return
	}
	// 报告模式（批三百零四，R7「交接」件）：session_id 非空=评估报告→链草稿预填——
	// 会话面走 sessGuard（可见性同 GetSession），素材=终报机读面服务端直读（不回传
	// 前端再上传，少一跳也少一个注入面）。
	if req.SessionID != nil && strings.TrimSpace(*req.SessionID) != "" {
		sid := strings.TrimSpace(*req.SessionID)
		if !sessGuard(ctx, c, sid) {
			return
		}
		d, err := deps.Chains.NlDraftFromReport(ctx, sid)
		if err != nil {
			failCoded(ctx, c, err)
			return
		}
		mw.SuccessResp(c, &chain.ChainNlDraftView{Ok: d.OK, SpecYaml: d.SpecYAML, Issues: d.Issues, Message: d.Message})
		return
	}
	d, err := deps.Chains.NlDraft(ctx, req.Text)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &chain.ChainNlDraftView{Ok: d.OK, SpecYaml: d.SpecYAML, Issues: d.Issues, Message: d.Message})
}

func (chainsHandlers) PromoteChainDraft(ctx context.Context, c *app.RequestContext) {
	// 批次二百零三沉淀通道：与 GetSession 同守卫面——sessGuard（会话可见性）+requireLogin
	//（草稿不落库但产出可编排 YAML，匿名面不开）。
	if !requireLogin(ctx, c) {
		return
	}
	var req chain.ChainPromoteDraftReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !sessGuard(ctx, c, req.SessionID) {
		return
	}
	d, err := deps.Chains.PromoteDraft(ctx, req.SessionID)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &chain.ChainPromoteDraftView{
		Ok: d.OK, SpecYaml: d.SpecYAML, Name: d.Name, Description: d.Description,
		Issues: d.Issues, Message: d.Message,
	})
}

func (chainsHandlers) ListStaleChainImpacts(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermPluginManage) {
		return
	}
	impacts, err := deps.Chains.StaleChainImpacts(ctx)
	if err != nil {
		codedRespOfStatus(c, 500, "体检失败: "+err.Error())
		return
	}
	out := make([]*chain.StaleChainImpactView, 0, len(impacts))
	for _, im := range impacts {
		out = append(out, &chain.StaleChainImpactView{
			Slug:           im.Slug,
			Name:           im.Name,
			MissingExperts: im.MissingExperts,
		})
	}
	mw.SuccessResp(c, &chain.StaleChainImpactsView{Impacts: out})
}

// toChainRevisionWire 服务修订视图 → thrift wire。
func toChainRevisionWire(r service.ChainRevisionView) *chain.ChainRevisionView {
	out := &chain.ChainRevisionView{
		Rev: int32(r.Rev), Hash: r.Hash, State: r.State,
		CreatedAt: r.CreatedAt.UTC().Format(time.RFC3339),
	}
	if r.Note != "" {
		n := r.Note
		out.Note = &n
	}
	if r.CreatedBy != "" {
		b := r.CreatedBy
		out.CreatedBy = &b
	}
	// #9 版本 diff：修订全文（空内容不给键，前端按缺省空串处理）。
	if r.SpecYAML != "" {
		s := r.SpecYAML
		out.SpecYaml = &s
	}
	return out
}

// toChainVersionsWire 服务版本总览 → thrift wire（非 optional list 恒空数组）。
func toChainVersionsWire(v *service.ChainVersionInfo) *chain.ChainVersionsView {
	out := &chain.ChainVersionsView{
		ChainID: v.ChainID, PublishedRev: int32(v.PublishedRev),
		LiveHash: v.LiveHash, Drifted: v.Drifted,
		Revisions: make([]*chain.ChainRevisionView, 0, len(v.Revisions)),
	}
	if v.PublishedHash != "" {
		h := v.PublishedHash
		out.PublishedHash = &h
	}
	for _, r := range v.Revisions {
		out.Revisions = append(out.Revisions, toChainRevisionWire(r))
	}
	return out
}

func (chainsHandlers) GetChainVersions(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !requireLogin(ctx, c) {
		return
	}
	var req chain.ChainVersionsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	tpl, err := deps.Chains.GetByID(ctx, req.ChainID)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	if !chainManageGuard(ctx, c, tpl) {
		return
	}
	info, err := deps.Chains.ChainVersions(ctx, req.ChainID)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, toChainVersionsWire(info))
}

func (chainsHandlers) SaveChainDraft(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !requireLogin(ctx, c) {
		return
	}
	var req chain.ChainSaveDraftReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	tpl, err := deps.Chains.GetByID(ctx, req.ChainID)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	if !chainManageGuard(ctx, c, tpl) {
		return
	}
	note := ""
	if req.Note != nil {
		note = *req.Note
	}
	row, _, err := deps.Chains.SaveDraft(ctx, req.ChainID, req.SpecYaml, note, viewerOf(c).Identity)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, toChainRevisionWire(service.ChainRevisionView{
		Rev: row.Rev, Hash: row.Hash, State: row.State, Note: row.Note,
		CreatedBy: row.CreatedBy, CreatedAt: row.CreatedAt,
	}))
}

func (chainsHandlers) PublishChain(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !requireLogin(ctx, c) {
		return
	}
	var req chain.ChainPublishReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	tpl, err := deps.Chains.GetByID(ctx, req.ChainID)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	if !chainManageGuard(ctx, c, tpl) {
		return
	}
	rev := 0
	if req.Rev != nil {
		rev = int(*req.Rev)
	}
	info, err := deps.Chains.PublishRevision(ctx, req.ChainID, rev, viewerOf(c).Identity)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, toChainVersionsWire(info))
}

func (chainsHandlers) RollbackChain(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !requireLogin(ctx, c) {
		return
	}
	var req chain.ChainRollbackReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	tpl, err := deps.Chains.GetByID(ctx, req.ChainID)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	if !chainManageGuard(ctx, c, tpl) {
		return
	}
	info, err := deps.Chains.RollbackRevision(ctx, req.ChainID, int(req.Rev), viewerOf(c).Identity)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, toChainVersionsWire(info))
}
