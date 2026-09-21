// common.go — handler 依赖注入（手写文件，hz update 不触碰）。
// 响应信封统一用 ekit mw.SuccessResp/ErrorResp/Fail：main 的 mw.DefaultMiddleware
// 栈已内置 TraceID + ResponseMiddleware（裸 JSON 自动包壳），wire 格式
// {code,data,message,trace_id} 与本项目原手写信封逐字段一致。
package bianque

import (
	"context"
	"encoding/json"
	"strings"

	"git.enjoye.top/enjoydream/ekit/observability/logx"
	"github.com/cloudwego/hertz/pkg/app"
	"gorm.io/gorm"

	mw "git.enjoye.top/enjoydream/ekit/middleware"
	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"

	"git.enjoye.top/enjoydream/agentkit/knowledge/rag"

	"git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// Deps handler 依赖；main 启动时经 Init 注入（生成 router 只做路由接线）。
type Deps struct {
	DB          *gorm.DB
	Sessions    *service.SessionSvc
	Approvals   *service.ApprovalSvc
	Hosts       *service.HostSvc
	Experts     *service.ExpertSvc
	Inventory   *service.InventorySvc
	Runbook     *service.RunbookSvc    // 会话提炼（RunbookSvc.Distill → CreateSkill 入库）
	Credentials *service.CredentialSvc // 凭证平面（spec 2026-09-11 §10）
	Automations *service.AutomationSvc // 定时自动化（spec 2026-09-11-automation）
	Chains      *service.ChainSvc      // 诊断链模板（spec 2026-09-18-chain-v2-workflow）
	Overview    *service.OverviewSvc   // 平台总览聚合（控制台仪表盘）
	Alerts      *service.AlertSvc      // 告警 webhook 接入（A2 告警驱动面）
	Settings    *service.SettingsSvc   // 设置页（LLM 配置读写+模型链热换装，spec 2026-09-20-console-settings-page）
	Users       *service.UserSvc       // 身份面（登录/注册/配额/邀请码，spec 2026-09-21-identity-isolation-accesslog）
	Feedback    *service.FeedbackSvc   // 诊断质量反馈（批次四十七，报告卡一键提交）
	KB          *rag.Local             // 知识检索（K2 控制台知识页；nil=knowledge.dir 未配置/不可用）
	KBDir       string                 // knowledge 目录（索引文档计数展示用）
	Bus         *eventbus.Bus
	Log         logx.Logger
}

// deps 包级依赖；Init 必须在任何请求到达前调用（main 里先于 router 注册）。
var deps Deps

// Init 注入 handler 依赖。
func Init(d Deps) { deps = d }

// warnf nil 安全日志（测试场景 Log 可缺省）。
func (d Deps) warnf(format string, args ...any) {
	if d.Log != nil {
		d.Log.Warnf(format, args...)
	}
}

func mustJSON(v any) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("{}")
	}
	return data
}

// operatorOf 请求操作者身份（批次二十七收敛 14 处 4 行样板）：鉴权关闭（Phase② 兼容）
// 时无身份可取，统一匿名兜底。
func operatorOf(c *app.RequestContext) string {
	if op := c.GetString(auth.OperatorContextKey); op != "" {
		return op
	}
	return "anonymous"
}

// clientIP 客户端 IP（XFF 首跳优先，反代 235 场景；无头回直连地址）。
func clientIP(c *app.RequestContext) string {
	if xff := string(c.GetHeader("X-Forwarded-For")); xff != "" {
		if i := strings.IndexByte(xff, ','); i >= 0 {
			xff = xff[:i]
		}
		return strings.TrimSpace(xff)
	}
	addr := c.RemoteAddr().String()
	if i := strings.LastIndexByte(addr, ':'); i > 0 {
		addr = addr[:i]
	}
	return strings.Trim(addr, "[]")
}

// viewerOf 请求查看者（身份隔离面单源）：登录态取 JWT sub+role；匿名以 X-Client-ID
// 锚定（缺头回落按 IP——非浏览器客户端仍受隔离与配额约束）。
func viewerOf(c *app.RequestContext) service.Viewer {
	ip := clientIP(c)
	identity := c.GetString(auth.OperatorContextKey)
	role := c.GetString(auth.RoleContextKey)
	if identity == "" {
		identity = service.AnonIdentity(strings.TrimSpace(string(c.GetHeader("X-Client-ID"))), ip)
	}
	if role == "" {
		role = auth.RoleAnonymous
	}
	return service.Viewer{Identity: identity, Role: role, IP: ip}
}

// sessGuard 会话归属守卫（身份隔离面）：不可见落 403 并返回 false；not found 等错误
// 照常 Fail。各会话端点在绑定参数后调一行 `if !sessGuard(...) { return }`。
func sessGuard(ctx context.Context, c *app.RequestContext, sessionID string) bool {
	ok, err := deps.Sessions.CanView(ctx, sessionID, viewerOf(c))
	if err != nil {
		mw.Fail(ctx, c, err)
		return false
	}
	if !ok {
		mw.Fail(ctx, c, ekiterrors.NewForbiddenError("无权访问该会话"))
		return false
	}
	return true
}

// bindReq 请求体绑定+校验统一入口（批次二十七收敛 39 处样板）：失败回 400 并返回 false，
// 调用方 `if !bindReq(...) { return }`。msgPrefix 保留存量两种文案（「请求体非法/请求参数非法」）。
func bindReq(c *app.RequestContext, req any, msgPrefix string) bool {
	if err := c.BindAndValidate(req); err != nil {
		mw.ErrorResp(c, 400, msgPrefix+": "+err.Error())
		return false
	}
	return true
}
