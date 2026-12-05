package bianque

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cloudwego/hertz/pkg/protocol/consts"

	credential "git.enjoye.top/enjoydream/bianque/biz/model/credential"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// credentials 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type credentialsHandlers struct{}

// credentialViewOf service 行 → wire 视图（永不携带明文；masked 已解析）。
func credentialViewOf(r *service.CredentialRow) *credential.CredentialView {
	v := &credential.CredentialView{
		Name: r.Name, Type: r.Type, Enabled: r.Enabled,
		Masked: r.Masked, Labels: r.Labels,
		LastTestReason: r.LastTestReason, CreatedAt: isoTime(r.CreatedAt), UpdatedAt: isoTime(r.UpdatedAt),
		StagedServers: r.StagedServers, UsedByPacks: r.UsedByPacks,
		Scope: r.Scope, TeamID: r.TeamID, Creator: r.Creator,
	}
	if r.LastTestAt != nil {
		v.LastTestAt = isoTime(*r.LastTestAt)
		v.HasLastTest = true
	}
	if r.LastTestOK != nil {
		v.LastTestOk = *r.LastTestOK
		v.HasLastTest = true
	}
	return v
}

// writeCredentialErr 凭证域错误映射：404→NOT_FOUND / 409→CONFLICT / 400→REQ_INVALID / 其余 failCoded。
func writeCredentialErr(ctx context.Context, c *app.RequestContext, err error) {
	switch {
	case errors.Is(err, credentials.ErrNotFound):
		codedRespOfStatus(c, 404, err.Error())
	case errors.Is(err, credentials.ErrDuplicate):
		codedRespOfStatus(c, 409, err.Error())
	case errors.Is(err, credentials.ErrInvalid):
		codedRespOfStatus(c, 400, err.Error())
	default:
		failCoded(ctx, c, err)
	}
}

func (credentialsHandlers) ListCredentials(ctx context.Context, c *app.RequestContext) {
	rows, err := deps.Credentials.List(ctx, viewerOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &credential.ListCredentialsView{Credentials: []*credential.CredentialView{}}
	for i := range rows {
		resp.Credentials = append(resp.Credentials, credentialViewOf(&rows[i]))
	}
	mw.SuccessResp(c, resp)
}

func (credentialsHandlers) CreateCredential(ctx context.Context, c *app.RequestContext) {
	v := entryViewerOf(c)
	var req credential.CreateCredentialReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	switch strings.TrimSpace(req.Scope) {
	case "", model.CredentialScopeGlobal:
		if !v.Admin() {
			codedRespOfStatus(c, 403, "全局作用域凭证仅管理员可建")
			return
		}
	case model.CredentialScopeTeam:
		if !v.Admin() && (deps.Teams == nil || !v.LoggedIn() || !deps.Teams.IsMember(ctx, req.TeamID, v.Identity)) {
			codedRespOfStatus(c, 403, "团队作用域凭证仅本队成员可建")
			return
		}
	case model.CredentialScopeUser:
		// 批次四百三十八：个人作用域凭证接能力矩阵（PermCredentialWrite = admin|user）。
		// 语义等价性：此前判据是「已登录即可建个人凭证」；矩阵下匿名档不持该能力
		// （匿名不持 platform.read ⇒ 匿名本就不是登录身份）⇒ 与旧判据逐字一致。
		if !bianqueauth.Can(v.Role, bianqueauth.PermCredentialWrite) {
			codedRespOfStatus(c, 403, "个人作用域凭证须登录后创建")
			return
		}
	}
	operator := operatorOf(c)
	row, err := deps.Credentials.Create(ctx, req.Type, req.Name, req.Fields, req.Labels, operator, req.Scope, req.TeamID, v)
	if err != nil {
		writeCredentialErr(ctx, c, err)
		return
	}
	mw.SuccessResp(c, credentialViewOf(row))
}

func (credentialsHandlers) UpdateCredential(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermCredentialManage) {
		return
	}
	var req credential.UpdateCredentialReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	operator := operatorOf(c)
	row, err := deps.Credentials.Update(ctx, req.Name, req.Fields, req.Labels, operator)
	if req.Scope != "" {
		// 作用域迁移维持 admin 面（requireAdmin 已过）：传升格 viewer，membership 断言零漂移
		if row, err = deps.Credentials.UpdateScope(ctx, req.Name, req.Scope, req.TeamID, operator, entryViewerOf(c)); err != nil {
			writeCredentialErr(ctx, c, err)
			return
		}
	}
	if err != nil {
		writeCredentialErr(ctx, c, err)
		return
	}
	mw.SuccessResp(c, credentialViewOf(row))
}

func (credentialsHandlers) DeleteCredential(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermCredentialManage) {
		return
	}
	var req credential.DeleteCredentialReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	operator := operatorOf(c)
	staged, err := deps.Credentials.Delete(ctx, req.Name, operator)
	if err != nil {
		writeCredentialErr(ctx, c, err)
		return
	}
	staged = nonNil(staged)
	mw.SuccessResp(c, &credential.CredentialDeleteView{Name: req.Name, StagedServers: staged})
}

func (credentialsHandlers) SetCredentialEnabled(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermCredentialManage) {
		return
	}
	var req credential.SetCredentialEnabledReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	operator := operatorOf(c)
	row, err := deps.Credentials.SetEnabled(ctx, req.Name, req.Enabled, operator)
	if err != nil {
		writeCredentialErr(ctx, c, err)
		return
	}
	mw.SuccessResp(c, credentialViewOf(row))
}

func (credentialsHandlers) TestCredential(ctx context.Context, c *app.RequestContext) {
	v := entryViewerOf(c)
	var req credential.TestCredentialReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !v.Admin() {
		if err := deps.Credentials.TestAllowed(ctx, req.Name, v); err != nil {
			writeCredentialErr(ctx, c, err)
			return
		}
	}
	operator := operatorOf(c)
	res, err := deps.Credentials.Test(ctx, req.Name, operator)
	if err != nil {
		writeCredentialErr(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &credential.CredentialTestView{
		Supported: res.Supported, Skipped: res.Skipped, Ok: res.OK, Reason: res.Reason, LatencyMs: res.LatencyMS,
	})
}

func (credentialsHandlers) ResyncCredentials(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermCredentialManage) {
		return
	}
	operator := operatorOf(c)
	results := deps.Credentials.Resync(ctx, operator)
	resp := &credential.CredentialResyncListView{}
	for _, r := range results {
		r.Refs = nonNil(r.Refs)
		r.Staged = nonNil(r.Staged)
		r.Skipped = nonNil(r.Skipped)
		resp.Servers = append(resp.Servers, &credential.CredentialResyncView{
			Server: r.Server, Refs: r.Refs, Staged: r.Staged, Skipped: r.Skipped,
		})
	}
	mw.SuccessResp(c, resp)
}

func (credentialsHandlers) NlCredentialDraft(ctx context.Context, c *app.RequestContext) {
	// 自然语言配置草稿（批次一百八十三）：与 chains/automations nl-draft 同权
	// requireLogin——草稿不落库但消耗 LLM 调用，匿名面不开；落库仍走 Create 的
	// requireAdmin，secret 类字段服务端强制剥离（确认表单里粘贴）。
	if !requireLogin(ctx, c) {
		return
	}
	var req credential.CredentialNlDraftReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	d, err := deps.Credentials.NlDraft(ctx, req.Text)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &credential.CredentialNlDraftView{
		Ok: d.OK, Type: d.Type, Name: d.Name, Fields: d.Fields, Labels: d.Labels,
		Scope: d.Scope, Issues: d.Issues, Message: d.Message,
	})
}

func (credentialsHandlers) CredOAuthAuthorize(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermCredentialOAuth) {
		return
	}
	var req credential.CredOAuthAuthorizeReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		codedRespOfStatus(c, 400, "name 不能为空")
		return
	}
	u, err := deps.Credentials.OAuthAuthorizeURL(ctx, req.Name)
	if err != nil {
		codedRespOfStatus(c, 400, err.Error())
		return
	}
	mw.SuccessResp(c, &credential.CredOAuthAuthorizeView{Name: req.Name, AuthURL: u})
}

func (credentialsHandlers) CredOAuthCallback(ctx context.Context, c *app.RequestContext) {
	var req credential.CredOAuthCallbackReq
	if err := c.BindAndValidate(&req); err != nil {
		c.String(consts.StatusBadRequest, err.Error())
		return
	}
	page := func(ok bool, msg string) {
		icon, color := "✅", "#388e3c"
		if !ok {
			icon, color = "❌", "#c62828"
		}
		body := fmt.Sprintf(`<!doctype html><meta charset="utf-8"><title>凭证授权</title>`+
			`<body style="font-family:system-ui;display:flex;align-items:center;justify-content:center;height:100vh;margin:0">`+
			`<div style="text-align:center"><div style="font-size:42px">%s</div>`+
			`<p style="color:%s">%s</p>`+
			`<p style="color:#999;font-size:13px">完成后请回到控制台刷新凭证页面；此页可关闭。</p></div>`+
			`<script>setTimeout(function(){window.close()},1500)</script>`, icon, color, msg)
		c.Data(consts.StatusOK, "text/html; charset=utf-8", []byte(body))
	}
	inst, err := deps.Credentials.OAuthHandleCallback(ctx, req.Code, req.State)
	if err != nil {
		deps.warnf("credential oauth callback 失败 (instance=%s): %v", inst, err)
		page(false, "授权失败：授权单不存在/已过期，或授权码交换被拒绝。请在凭证页面重新发起授权。")
		return
	}
	page(true, "凭证 "+inst+" 授权成功，token 已密封落库。")
}
