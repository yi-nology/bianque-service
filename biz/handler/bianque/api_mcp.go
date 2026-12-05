package bianque

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/protocol/consts"

	mcp "git.enjoye.top/enjoydream/bianque/biz/model/mcp"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// mcp 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type mcpHandlers struct{}

func (mcpHandlers) ListMcp(ctx context.Context, c *app.RequestContext) {
	// 管理面闸（2026-10-23 安全评测补）：同族写面（SetMcpEnabled / ProbeMcpServer /
	// SetMcpGovernance）本就是 requireAdmin，唯独**读面**没挂 ⇒ 任意登录用户（含
	// viewer 只读档）读到全部 MCP server 的**启动命令行**与**在途 OAuth 授权 URL
	//（含 state=）**——后者泄露 = 授权流可被抢先完成（非 admin 用自己的 IdP 账号换
	// code，回调把 token 绑到服务端 MCP server 上）。
	if !requirePerm(ctx, c, bianqueauth.PermMcpManage) {
		return
	}
	rows, err := deps.Inventory.MCPServers(ctx)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &mcp.ListMcpView{}
	for _, r := range rows {
		tn, gb := r.ToolNames, r.GrantedBy
		tn = nonNil(tn)
		gb = nonNil(gb)
		ubs := nonNil(r.UsedBySkills)
		dt, ut := r.DeclaredTools, r.UndeclaredTools
		dt = nonNil(dt)
		ut = nonNil(ut)
		var risks []*mcp.ToolRisk
		for _, tr := range r.ToolRisks {
			risks = append(risks, &mcp.ToolRisk{Name: tr.Name, Level: tr.Level})
		}
		resp.Servers = append(resp.Servers, &mcp.McpServerView{
			Name: r.Name, Command: r.Command, Enabled: r.Enabled,
			Overridden: r.Overridden, Tools: tn, GrantedBy: gb,
			UsedBySkills:    ubs,
			ManifestVersion: r.ManifestVersion, DeclaredTools: dt, UndeclaredTools: ut,
			// 状态面（批次五十六 B）：两态启停 + 连接态 + 风险徽标。
			ConfEnabled: r.ConfEnabled, RuntimeEnabled: r.RuntimeEnabled,
			Status: r.Status, Transport: r.Transport,
			ToolCount: int64(r.ToolCount), LastError: r.LastError,
			FailureKind: r.FailureKind, ToolRisks: risks,
			// OAuth（批次五十六 C）：授权必需态挂 URL（控制台按钮跳转）。
			AuthURL: r.AuthURL, HasAuth: r.HasAuth,
			// 治理面（批次一百八十七）：包声明溯源+激活位+凭证绑定生效视图。
			FromPack: r.FromPack, PackActivated: r.PackActivated,
			Credentials: nonNil(r.Credentials), CredsOverridden: r.CredsOverridden,
		})
	}
	mw.SuccessResp(c, resp)
}

func (mcpHandlers) SetMcpEnabled(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermMcpManage) {
		return
	}
	var req mcp.SetMcpEnabledReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	operator := operatorOf(c)
	if err := deps.Inventory.SetMCPServerEnabled(ctx, req.Name, req.Enabled, operator); err != nil {
		if errors.Is(err, service.ErrConfDisabled) {
			codedRespOfStatus(c, 400, err.Error())
			return
		}
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &mcp.McpToggleView{Name: req.Name, Enabled: req.Enabled})
}

func (mcpHandlers) McpOAuthCallback(ctx context.Context, c *app.RequestContext) {
	var req mcp.OAuthCallbackReq
	if err := c.BindAndValidate(&req); err != nil {
		c.String(consts.StatusBadRequest, err.Error())
		return
	}
	page := func(ok bool, msg string) {
		icon, color := "✅", "#388e3c"
		if !ok {
			icon, color = "❌", "#c62828"
		}
		body := fmt.Sprintf(`<!doctype html><meta charset="utf-8"><title>MCP 授权</title>`+
			`<body style="font-family:system-ui;display:flex;align-items:center;justify-content:center;height:100vh;margin:0">`+
			`<div style="text-align:center"><div style="font-size:42px">%s</div>`+
			`<p style="color:%s">%s</p>`+
			`<p style="color:#999;font-size:13px">完成后请回到控制台刷新 MCP 页面；此页可关闭。</p></div>`+
			`<script>setTimeout(function(){window.close()},1500)</script>`, icon, color, msg)
		c.Data(consts.StatusOK, "text/html; charset=utf-8", []byte(body))
	}
	if deps.OAuth == nil {
		page(false, "本实例未启用 MCP OAuth")
		return
	}
	if req.Code == "" || req.State == "" {
		page(false, "回调缺少 code/state 参数（授权流程不完整）")
		return
	}
	server, err := deps.OAuth.CompleteCallback(ctx, req.Code, req.State)
	if err != nil {
		deps.warnf("mcp oauth callback 失败: %v", err) // 错误细节只进日志——token/中间量不回浏览器
		page(false, "授权失败：授权单不存在/已过期，或授权码交换被拒绝。请在 MCP 页面重新发起授权。")
		return
	}
	page(true, "MCP server「"+server+"」授权成功")
}

func (mcpHandlers) SetMcpGovernance(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermMcpManage) {
		return
	}
	var req mcp.SetMcpGovernanceReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if strings.TrimSpace(req.Server) == "" {
		codedRespOfStatus(c, 400, "server 不能为空")
		return
	}
	u := service.McpGovernanceUpdate{Activated: req.Activated}
	if req.Credentials != nil {
		u.Credentials = &req.Credentials
	}
	if req.ClearCredentials != nil {
		u.ClearCredentials = *req.ClearCredentials
	}
	operator := operatorOf(c)
	if err := deps.Inventory.SetMCPServerGovernance(ctx, req.Server, u, operator); err != nil {
		codedRespOfStatus(c, 400, err.Error())
		return
	}
	mw.SuccessResp(c, &mcp.McpGovernanceView{Server: req.Server, Activated: req.Activated != nil && *req.Activated})
}

func (mcpHandlers) ProbeMcpServer(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermMcpManage) {
		return
	}
	var req mcp.McpProbeReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, err := deps.Inventory.ProbeMCPServer(pctx, req.Name)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	view := &mcp.McpProbeView{
		Name: req.Name, Status: res.Status, LastError: res.LastError,
		FailureKind: res.FailureKind, ToolCount: int64(res.ToolCount),
		AuthURL: res.AuthURL, ElapsedMs: res.ElapsedMs,
	}
	for _, t := range res.Tools {
		view.Tools = append(view.Tools, &mcp.McpToolDetailView{
			Name: t.Name, Description: t.Description, Risk: t.Risk, InputSchema: t.InputSchema,
		})
	}
	mw.SuccessResp(c, view)
}
