// run_http.go — HTTP 服务装配（自 run.go 拆出）：hertz 构造/中间件栈/安全响应头/鉴权/
// 访问日志/控制台注册/健康检查项，另收 MCP Server 形态拉起。
package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"fmt"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/protocol/consts"
	agentkitmcp "github.com/oagentkit/mcpkit/mcp"
	"github.com/oekit/bootstrap"
	"github.com/oekit/hertz/health"
	"github.com/oekit/logx"
	mw "github.com/oekit/middleware"
	"gorm.io/gorm"

	bianque "git.enjoye.top/enjoydream/bianque/biz/handler/bianque"
	"git.enjoye.top/enjoydream/bianque/internal/accesslog"
	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	bianqueconsole "git.enjoye.top/enjoydream/bianque/internal/console"
	"git.enjoye.top/enjoydream/bianque/internal/errcode"
	"git.enjoye.top/enjoydream/bianque/internal/extapi"
	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
	mcpserver "git.enjoye.top/enjoydream/bianque/internal/mcpserver"
	"git.enjoye.top/enjoydream/bianque/internal/openaicompat"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	"git.enjoye.top/enjoydream/bianque/internal/terminal"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-runtime/trace"
)

// buildHTTPServer HTTP 服务装配：读超时/空闲超时/头部上限（慢速请求资源耗尽守卫；
// 2026-09-22 安全批）。不设 WriteTimeout：SSE 事件流是长响应，按响应起点计的写超时
// 会掐断心跳正常的流。访问行为日志（spec 2026-09-21-identity-isolation-accesslog §6）
// 须挂 auth 之后（身份取自其上下文注入）；异步批量落库——AddResource 注册在调用方
// （hertz/db 之后，逆序关停 = hertz 排空在途请求 → flush 尾批 → 才关 DB）。
func buildHTTPServer(rootCtx context.Context, cfg *conf.Config, log logx.Logger, authn *bianqueauth.Authenticator,
	trustedCIDRs []string, db *gorm.DB, sqlDB *sql.DB,
	effectiveMCP map[string]conf.MCPServer, pool *agentkitmcp.Pool,
	sessions *service.SessionSvc) (*server.Hertz, *accesslog.Logger) {
	h := server.Default(
		server.WithHostPorts(fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port)),
		server.WithReadTimeout(30*time.Second),
		server.WithIdleTimeout(120*time.Second),
		server.WithMaxHeaderBytes(1<<20),
	)
	// oekit middleware v0.2.0 零指标强制（批三百四十二迁移）：HTTP 指标从默认栈拆出，
	// 显式拼装在栈最前保住原 /metrics 观测面（service=bianque、缺省 namespace=http、
	// 注册表=统一 Registry，与旧 StackConfig 默认行为等价）。
	h.Use(mw.NewPrometheusMetrics(mw.PrometheusConfig{
		ServiceName: "bianque",
		SkipPaths:   []string{"/metrics", "/ping", "/health", "/healthz", "/readyz", "/console"},
	}).Middleware())
	for _, m := range mw.DefaultMiddleware(mw.StackConfig{
		SkipPaths: []string{"/metrics", "/ping", "/health", "/healthz", "/readyz", "/console"},
	}) {
		h.Use(m)
	}
	// 安全响应头（全局）：nosniff/防点击劫持/引用策略 + 基础 CSP。API 响应上 CSP 无效
	// 但无害（浏览器只在 HTML 导航时执行）。
	h.Use(func(ctx context.Context, c *app.RequestContext) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "strict-origin-when-cross-origin")
		c.Header("Content-Security-Policy",
			"default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; "+
				"img-src 'self' data: blob:; connect-src 'self'; font-src 'self' data:")
		// 缓存/跨窗隔离分档（批次一百六十四）：API 响应一律 no-store——凭据面/运营数据
		// 不进浏览器与共享缓存；控制台页面补 COOP 跨窗隔离（API 上无意义）。
		p := string(c.Request.URI().Path())
		if strings.HasPrefix(p, "/api/") {
			c.Header("Cache-Control", "no-store")
		} else if strings.HasPrefix(p, "/console") || strings.HasPrefix(p, "/assets") {
			c.Header("Cross-Origin-Opener-Policy", "same-origin")
		}
		c.Next(ctx)
	})
	// 匿名端点预鉴权 per-IP 限流（批次一百六十四）：auth/hooks/alerts/shares 四族在
	// 鉴权前就有 bcrypt/DB/验签等真实每请求成本，per-IP 滑窗防打点放大。缺省 600/min
	//（security.anon_ip_rate_per_min：0=显式关）；挂 auth 之前，被拒请求不落访问日志
	// 不做后端工作。反代部署须声明 trusted_proxies 才按真实客户端分桶（否则共享反代桶）。
	anonPerMin := 600
	if cfg.Security.AnonIPRatePerMin != nil {
		anonPerMin = *cfg.Security.AnonIPRatePerMin
	}
	if guard := bianque.AnonIPRateGuard(anonPerMin); guard != nil {
		h.Use(guard)
	}
	// D2 鉴权：enabled 时 API 强制 Bearer JWT（console 页面/探活/metrics 匿名放行，见 auth 包）。
	h.Use(authn.Middleware())
	// viewer 只读闸（批次二百六十七 RBAC）：全局只读档的写面单点拦截——50+ 写端点
	// 逐个埋必然漏，中间件按「角色×方法×豁免表」谓词一刀切。挂在 authn 之后
	//（角色取自其上下文注入）；匿名档不拦（匿名提问=建会话是 isolation 既有产品
	// 语义，走 anon 配额闸而非本闸）。权限矩阵单源见 internal/auth/rbac.go。
	h.Use(func(ctx context.Context, c *app.RequestContext) {
		if viewerWriteBlocked(c.GetString(bianqueauth.RoleContextKey),
			string(c.Method()), string(c.Request.URI().Path())) {
			bianque.CodedErrorResp(c, consts.StatusForbidden, errcode.Forbidden, "只读账户不可执行写操作（role=viewer）", nil)
			return // 不调 c.Next 即终止后续链路（auth 中间件同款语义）
		}
		c.Next(ctx)
	})
	// /metrics 抓取令牌闸（批次一百六十二攻击面收敛）：security.metrics_token 设置后
	// 匿名抓取一律 401（恒时比对，同 webhook/mcp server 口径）——指标面含模型名/
	// 调用量/成本/熔断态等运营情报。缺省空=匿名可抓现行不变；Prometheus 侧配
	// bearer_token 即可平滑启用。挂在 auth 之后无碍：metrics 在 auth 的匿名前缀内，
	// 本闸只在其上加严不放宽。
	if guard := metricsTokenGuard(cfg.Security.MetricsToken); guard != nil {
		h.Use(guard)
		log.Infof("metrics 抓取令牌闸已启用（/metrics 匿名抓取将 401）")
	}
	var accessLogger *accesslog.Logger
	if cfg.AccessLogOn() {
		accessLogger = accesslog.New(db, trustedCIDRs)
		accessLogger.RunCleaner(rootCtx, cfg.AccessLog.RetentionDays)
		h.Use(accessLogger.Middleware())
		log.Infof("访问行为日志已启用（保留 %d 天）", cfg.AccessLog.RetentionDays)
	}
	bianqueconsole.Register(h, webDist())
	// 控制台页面终端面（批次四百五十五）：本机 PTY + WebSocket。
	// ⭐ 缺省硬关（console.terminal.enabled 缺省 false）——开启即等于把服务端
	// shell 交给浏览器用户，判定权在管理员手里。端点**恒注册**（缺省时返回明确
	// 的 403「未开启」而不是 404——404 会让人以为是路径写错）。
	terminalMgr := terminal.New(terminal.Config{
		Enabled:     cfg.Console.Terminal.Enabled,
		Shell:       cfg.Console.Terminal.Shell,
		IdleTimeout: time.Duration(cfg.Console.Terminal.IdleTimeout),
		MaxSessions: cfg.Console.Terminal.MaxSessions,
	}, log)
	terminalMgr.SetAuthn(authn)
	// 目标主机解析（依赖注入）：先校验会话可见性，再取诊断目标主机。
	// ⭐ 客户端**不能指定任意主机**（那��横向移动面）——目标由服务端从会话解析。
	terminalMgr.SetHostResolver(func(ctx context.Context, sessionID, identity, role string) (string, error) {
		ok, err := sessions.CanView(ctx, sessionID, service.Viewer{Identity: identity, Role: role})
		if err != nil {
			return "", err
		}
		if !ok {
			return "", ekiterrors.New("无权访问该会话")
		}
		sess, _, err := sessions.Get(ctx, sessionID)
		if err != nil {
			return "", err
		}
		if sess == nil {
			return "", ekiterrors.New("会话不存在")
		}
		return sess.Host, nil
	})
	terminal.Register(h, terminalMgr, log)
	if cfg.Console.Terminal.Enabled {
		terminalMgr.StartReaper(rootCtx.Done(), time.Minute)
		log.Warnf("控制台页面终端面已开启（本机 PTY；仅 admin 角色可用；空闲 %s 回收）",
			terminalMgr.IdleTimeout())
	}
	// 健康检查：db 基础项 + 工具面（mcp-tools：command 模式 server 逐个跑本地 selfcheck，
	// TTL 缓存；url 模式/disabled 跳过）——工具面坏了在 /health 直接显形，不必等首次诊断调用踩雷。
	// selfcheck:false（第三方 MCP 二进制如 k8sgpt serve --mcp 无 selfcheck 子命令）在此
	// 预过滤——可用性降级为首次 tools/list 懒探测，不判死 /health。
	selfcheckCfgs := make(map[string]conf.MCPServer, len(cfg.MCP.Servers))
	for name, sc := range cfg.MCP.Servers {
		if sc.DoSelfcheck() {
			selfcheckCfgs[name] = sc
		}
	}
	healthCheckers := []*health.Checker{health.NamedDBChecker("db", sqlDB)}
	// url 模式 server 探活（批次五十三续，接 agentkit PingHealth）：selfcheck 子命令
	// 仅限本地二进制，url server（k8sgpt 等）此前完全无健康检查——崩溃后 /health
	// 依旧全绿（无声死亡），靠首次诊断踩雷才暴露。强制建连+tools/list 实测。
	var urlServers []string
	for name, sc := range effectiveMCP {
		if sc.IsEnabled() && sc.URL != "" {
			urlServers = append(urlServers, name)
		}
	}
	if len(urlServers) > 0 && pool != nil {
		healthCheckers = append(healthCheckers, health.NamedChecker("mcp-url",
			mcpclient.PingHealth(pool, urlServers, time.Minute, time.Now)))
	}
	if len(selfcheckCfgs) > 0 {
		healthCheckers = append(healthCheckers, health.NamedChecker("mcp-tools",
			mcpclient.SelfcheckHealth(selfcheckCfgs, time.Minute, time.Now)))
	} else if len(cfg.MCP.Dropped) > 0 {
		// 工具面「整体剔除」是最坏形态：不注册检查项时 /health 只剩 db 全绿，恰恰掩盖
		// 故障（2026-09-20 真 LLM 评测三连挂的根因）——显式注册恒失败项，让缺失在探活
		// 直接显形，等首次诊断踩雷才暴露。
		dropped := strings.Join(cfg.MCP.Dropped, "、")
		healthCheckers = append(healthCheckers, health.NamedChecker("mcp-tools",
			func(ctx context.Context) error {
				return ekiterrors.Newf("0 个 MCP server 可用（启动时 env 展开为空被剔除: %s）；修复: export BQ_TOOLS_BIN=<bianque-tools> 等引用变量后重启", dropped)
			}))
	}
	health.RegisterHealthRoutes(h, health.WithCheckers(healthCheckers...))
	// 存活/就绪探针分离（批次二百七十三，企业级 P0）：/healthz=liveness——进程活着即
	// 200 零依赖（k8s liveness 不得挂 DB：DB 抖动重启进程是把依赖故障放大成平台故障）；
	// /readyz=readiness——db ping 快探（依赖就绪才接流量）。/health 深检保持原语义
	//（诊断面继续用工具面自检），k8s 探针自此可分开配。
	h.GET("/healthz", func(_ context.Context, c *app.RequestContext) {
		c.JSON(consts.StatusOK, map[string]any{"status": "ok"})
	})
	h.GET("/readyz", func(ctx context.Context, c *app.RequestContext) {
		if err := sqlDB.PingContext(ctx); err != nil {
			c.JSON(consts.StatusServiceUnavailable, map[string]any{"status": "not_ready", "db": err.Error()})
			return
		}
		c.JSON(consts.StatusOK, map[string]any{"status": "ready"})
	})
	return h, accessLogger
}

// metricsTokenGuard /metrics 抓取令牌闸（批次一百六十二攻击面收敛）：token 空=
// nil（零行为，现行匿名抓取不变）；设置后仅 /metrics 路径要求 Bearer 恒时匹配，
// 其余路径透传。独立函数便于单测（buildHTTPServer 装配成本高）。
func metricsTokenGuard(token string) app.HandlerFunc {
	if token == "" {
		return nil
	}
	return func(ctx context.Context, c *app.RequestContext) {
		if string(c.Request.URI().Path()) != "/metrics" {
			c.Next(ctx)
			return
		}
		bearer, ok := strings.CutPrefix(string(c.GetHeader("Authorization")), "Bearer ")
		if !ok || subtle.ConstantTimeCompare([]byte(bearer), []byte(token)) != 1 {
			c.Header("WWW-Authenticate", `Bearer realm="bianque-metrics"`)
			bianque.CodedErrorResp(c, consts.StatusUnauthorized, errcode.Unauthorized, "metrics 抓取需令牌（security.metrics_token）", nil)
			return
		}
		c.Next(ctx)
	}
}

// viewerWriteExempt viewer 档写方法豁免前缀（只读账户仍须能走身份流程：重新登录/
// 改自己口令/OIDC 流转——否则 viewer 一旦 token 过期即被永久锁死在系统外）。
var viewerWriteExempt = []string{
	"/api/v1/auth/login",
	"/api/v1/auth/password",
	"/api/v1/auth/oidc/",
}

// viewerWriteBlocked 只读档写闸谓词（批次二百六十七；**批次四百三十八：档位判定改
// 矩阵派生**）。纯函数独立于装配便于钉测：
//
//   - 档位判定：只读档（**能力集不含任何写类能力**——由 internal/auth 的能力矩阵
//     推导，不再硬编码「role==viewer」）⇒ 写面全禁；
//   - 匿名档豁免（匿名写面由 anon 配额闸治理，见 auth.WriteBlocked）；
//   - 写方法 = 非 GET/HEAD/OPTIONS；豁免前缀表让只读账户仍能走身份流程（重新登录/
//     改自己口令/OIDC 流转——否则 viewer 一旦 token 过期即被永久锁死在系统外）。
//
// 语义等价性：矩阵下唯一「零写类能力」的档位就是 viewer ⇒ 与旧实现逐字一致。
func viewerWriteBlocked(role, method, path string) bool {
	if !bianqueauth.WriteBlocked(role) {
		return false
	}
	switch method {
	case "GET", "HEAD", "OPTIONS":
		return false
	}
	for _, pre := range viewerWriteExempt {
		// 归一后匹配（auth 中间件同款纪律）：等值或 base+"/" 子路径才豁免，
		// 防 /api/v1/auth/login-device 类同前缀碰撞路径被误放行。
		base := strings.TrimSuffix(pre, "/")
		if path == base || strings.HasPrefix(path, base+"/") {
			return false
		}
	}
	return true
}

// startMCPServerForm MCP Server 形态（批次九十六，G6）：缺省硬关；enabled 而 token 空=
// 启动失败（裸奔 MCP=任意内网进程可建会话烧 token）。工具全走 service 治理链（机器身份）。
func startMCPServerForm(cfg *conf.Config, app *bootstrap.App, log logx.Logger,
	sessions *service.SessionSvc, memorySvc *service.MemorySvc) (*mcpserver.Server, error) {
	if !cfg.McpServer.Enabled {
		return nil, nil
	}
	if cfg.McpServer.Token == "" {
		return nil, ekiterrors.New("mcp_server.enabled 但 token 为空（裸奔 MCP 拒绝启动；配置 mcp_server.token 或 BQ_MCP_SERVER_TOKEN）")
	}
	addr := cfg.McpServer.Addr
	if addr == "" {
		addr = "127.0.0.1:8976"
	}
	mcpSrv := mcpserver.New(sessions, memorySvc, mcpserver.Config{Token: cfg.McpServer.Token, Addr: addr})
	mcpAddr := addr
	app.GoBackground("mcp-server", func(ctx context.Context) {
		log.Warnf("MCP Server 形态已开启，监听 %s（工具 6 个，token 鉴权）", mcpAddr)
		if err := mcpSrv.Start(); err != nil {
			log.Errorf("MCP Server 退出: %v（端口占用/配置变化后需重启）", err)
		}
	})
	return mcpSrv, nil
}

// startOpenAICompatForm OpenAI 兼容 chat/completions 形态（批次二百八十二）：mcpserver
// 同治理口径——缺省硬关；enabled 而 token 空=启动失败（裸奔=任意内网进程可建会话烧
// token）。会话/事件走 service 治理链（机器身份 creator=openai:server，policy 钉 plan）。
func startOpenAICompatForm(cfg *conf.Config, app *bootstrap.App, log logx.Logger,
	sessions *service.SessionSvc, hub *eventbus.Hub, db *gorm.DB) (*openaicompat.Server, error) {
	if !cfg.OpenAICompat.Enabled {
		return nil, nil
	}
	if cfg.OpenAICompat.Token == "" {
		return nil, ekiterrors.New("openai_compat.enabled 但 token 为空（裸奔 OpenAI 形态拒绝启动；配置 openai_compat.token 或 BQ_OPENAI_COMPAT_TOKEN）")
	}
	addr := cfg.OpenAICompat.Addr
	if addr == "" {
		addr = openaicompat.DefaultAddr
	}
	srv := openaicompat.New(sessions, hub, db, openaicompat.Config{Token: cfg.OpenAICompat.Token, Addr: addr})
	app.GoBackground("openai-compat", func(ctx context.Context) {
		log.Warnf("OpenAI 兼容 chat 形态已开启，监听 %s（POST /v1/chat/completions，token 鉴权，policy=plan）", addr)
		if err := srv.Start(); err != nil {
			log.Errorf("OpenAI 兼容形态退出: %v（端口占用/配置变化后需重启）", err)
		}
	})
	return srv, nil
}

// startExtAPIForm 外部接入面（批次四百四十九）：mcpserver/openai 同治理口径——缺省
// 硬关；enabled 而 token 空=启动失败（裸奔=任意内网程序可建会话烧 token）。
//
// 挂件脚本与 REST **同源同端口**（挂件从本服务取 ⇒ 宿主页面零 CORS 配置即可用；
// 跨源嵌入才需 ext_api.allowed_origins）。policy 钉 plan（外部程序无审批面）。
func startExtAPIForm(cfg *conf.Config, app *bootstrap.App, log logx.Logger,
	sessions *service.SessionSvc, chains *service.ChainSvc, hub *eventbus.Hub, db *gorm.DB,
	traceC *trace.Collector) (*extapi.Server, error) {
	if !cfg.ExtAPI.Enabled {
		return nil, nil
	}
	if cfg.ExtAPI.Token == "" {
		return nil, ekiterrors.New("ext_api.enabled 但 token 为空（裸奔外部接入面拒绝启动；配置 ext_api.token 或 BQ_EXT_API_TOKEN）")
	}
	addr := cfg.ExtAPI.Addr
	if addr == "" {
		addr = extapi.DefaultAddr
	}
	srv := extapi.New(sessions, chains, hub, db, extapi.Config{
		Token: cfg.ExtAPI.Token, Addr: addr, AllowedOrigins: cfg.ExtAPI.AllowedOrigins,
		Trace: traceC,
	})
	app.GoBackground("ext-api", func(ctx context.Context) {
		log.Warnf("外部接入面已开启，监听 %s（挂件 /widget.js + 工作流 REST，token 鉴权，policy=plan）", addr)
		if err := srv.Start(); err != nil {
			log.Errorf("外部接入面退出: %v（端口占用/配置变化后需重启）", err)
		}
	})
	return srv, nil
}
