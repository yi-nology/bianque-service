// Package auth D2 鉴权：JWT（HS256）。
// enabled=false（缺省）时 API 放行——但若请求带了 Bearer 仍宽容解析并注入身份
// （身份隔离面 spec 2026-09-21-identity-isolation-accesslog 依赖它：登录态在
// 「不强制登录」模式下同样生效）；解析失败按匿名，不拦。
// enabled=true 时 API 强制 Bearer token，校验通过后把 sub/role claim 注入请求上下文
// （c.Get(OperatorContextKey/RoleContextKey)）——审批 operator 自此取自 token 而非请求体
// （D-2：审计身份不可由调用方自报）。
// /console /assets（控制台页面）、/health /ping /metrics（探活/抓取）、登录/注册/
// 分享 resolve（自带凭据语义）匿名放行。
package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/golang-jwt/jwt/v4"

	"github.com/oekit/gormx/tenant"
	mw "github.com/oekit/middleware"
	jwtmw "github.com/oekit/middleware/contrib"
)

// OperatorContextKey 中间件注入操作者身份（JWT sub）的上下文键。
const OperatorContextKey = "bianque.operator"

// RoleContextKey 中间件注入身份角色（JWT role claim）的上下文键。
const RoleContextKey = "bianque.role"

// ShareSessionContextKey 中间件注入分享 JWT 的 share_session claim 的上下文键
// （批次一百六十攻击面收敛）：分享 token 主体据此被钉在其被授权的那个会话上
// （service 层 canView 消费）；无 claim 或非分享 token 不注入，读侧空串即非分享主体。
const ShareSessionContextKey = "bianque.share_session"

// AuthMethodContextKey 中间件注入认证方式（"jwt" / "access_token"）。
// 访问密钥管理端点据此拒绝「用密钥再签发密钥」（限制失窃密钥的持久化能力）。
const AuthMethodContextKey = "bianque.auth_method"

// AuthMethodJWT / AuthMethodAccessToken 认证方式词表。
const (
	AuthMethodJWT         = "jwt"
	AuthMethodAccessToken = "access_token"
)

// AccessTokenPrefix 个人访问密钥明文前缀（0.14.0）。鉴权中间件据此把外部密钥
// 与 JWT 分流；token 服务同用该常量（单一词表）。
const AccessTokenPrefix = "bqpat_"

// 角色词表（role claim 值域；身份面单源）。RoleViewer（只读档，批次二百六十七）
// 定义在 rbac.go——权限矩阵同文件。
const (
	RoleAdmin     = "admin"
	RoleUser      = "user"
	RoleAnonymous = "anonymous"
)

// RoleDisabled 停用档（批次四百三十八）：**账号被管理员停用后的终态标记**。
//
// 它不是能力档位（不在 rbac.go 的矩阵里 ⇒ 矩阵查表恒 false ⇒ 无任何能力），
// 而是「这个身份已作废」的显式信号——让停用**即刻生效**而不必等 JWT TTL 到期：
// 停用前签发的 token 在下一次请求被角色对账（service.UserSvc.ResolveRole）改写
// 成该档 ⇒ 中间件直接 401。
//
// ⚠️ 为什么不让停用账号收敛成 anonymous：anonymous 是**公开档**（匿名可建会话、
// 走 anon 配额）⇒ 停用账号的存量 token 仍能以匿名身份继续用平台（身份被抹掉但
// 通行还在）。停用必须等于「这个 token 作废」⇒ 单独一档 + 中间件硬拒。
//
// ⚠️ **不可被授予**：roleOf 只认 claim 里的四个既有值，伪造 role=disabled 的 token
// 解析成 anonymous（无能力）；ValidGlobalRole 亦拒它（只有 admin|user|viewer
// 可被指派）。
const RoleDisabled = "disabled"

// anonymousPrefixes 免鉴权前缀（控制台页面与静态资源匿名；探活/指标供基础设施抓取）。
// /favicon.ico：浏览器隐式请求不带 JWT，401 只会在控制台刷噪音（控制台 HTML 未引用图标）。
// /api/v1/alerts/webhook：自带凭据的机器面（Bearer webhook_token，handler 常量时间比对），
// Alertmanager 不会带 JWT——auth.enabled 下若不豁免，A2 告警面被 JWT 中间件整体 401。
// /api/v1/hooks/：同款自带凭据机器面（批次八十四事件源 Bearer 源密钥/HMAC 签名，handler
// 恒时比对）——豁免缺席使 authn 部署上事件源整体 401 不可达（批次一百一十二 A94d 实弹
// 抓出：A87 起存量，e2e 主实例 authn 关故从未显形）。
// /api/v1/auth/login|register：登录/注册本身即获取身份的入口（豁免防鸡生蛋）。
// /api/v1/shares/：只读分享 resolve 以 URL token 为凭据（匿名查看者的授权即 token 本身）。
// /api/v1/mcp/oauth/callback 与 /api/v1/credentials/oauth/callback：IdP 302 回调落点
// 是裸 GET 不带 Bearer（批次五十六 C/批次一百九十七）——CSRF 防护由 state 对账承担
// （单次+5min TTL+服务端持有 PKCE verifier），token 交换需服务端凭据，匿名可见不构成
// 风险。**批三百一十七实弹补洞**：cred 回调（批一百九十七 后加）漏进豁免清单——正是
// 下面「豁免清单漏后加入站面」反模式的又一实例（authn 部署上浏览器重定向前端到 401，
// OAuth 流最后一步断；沙盘 fakeidp 全链过=authn 关故从未显形，A94d 同型）。
// /api/v1/im/wecom/：企微回调机器面（批次一百六十补豁免）——GET 验证 URL 校验与 POST
// 消息都由企微服务器发起，凭据语义=SHA1 验签+AES 解密（handler 侧恒时比对），与
// alerts/webhook 同款「自带凭据机器面」；豁免缺席使 authn 部署上企微回调整体 401
// （同批次一百一十二 /hooks 缺口同型：豁免清单漏了后加的入站机器面）。
var anonymousPrefixes = []string{"/console", "/assets", "/health", "/healthz", "/readyz", "/ping", "/metrics", "/favicon.ico",
	"/api/v1/alerts/webhook", "/api/v1/hooks/", "/api/v1/auth/login", "/api/v1/auth/register",
	"/api/v1/shares/", "/api/v1/mcp/oauth/callback", "/api/v1/credentials/oauth/callback",
	"/api/v1/auth/oidc/", "/api/v1/im/wecom/"}

// Config 鉴权配置。
type Config struct {
	Enabled   bool
	JWTSecret string
	TokenTTL  time.Duration
	User      string // 签发者标识（mint 时写 sub）
}

// Authenticator 提供 JWT 中间件与签发能力。
type Authenticator struct {
	enabled bool
	user    string
	secret  []byte
	// roleOverride 角色对账覆盖（批次二百七十二 即时吊销面；SetRoleOverride 注入）：
	// JWT role claim 只是签发时刻快照（TTL 12h），以 DB 行为真相源改写——SetRole 后
	// 旧 token 不再吃 TTL 窗口。nil=原语义零开销。
	roleOverride func(username, claimRole string) string
	// tokenRevoked 令牌作废判定（批次四百四十三：全量吊销面；SetTokenRevokedChecker
	// 注入）：claim 代次与 DB 行不匹配 ⇒ 该 token 已作废（改密/停用等安全事件触发）。
	// nil=不检查（零开销）。
	tokenRevoked func(username, claimRole string, claimEpoch int64) bool
	// mustChangePwd 强制改密判定（批次四百四十三：初始口令治理；SetMustChangeChecker
	// 注入）：账号仍持初始口令 ⇒ 除改密面外的 API 一律拒（403）。
	// nil=不检查（零开销）。
	mustChangePwd func(username string) bool
	// isolation 会话隔离开关（conf auth.isolation；批733 起同时驱动 tenant 谓词的
	// ctx 注入：开=按身份进 creator 桶，关=WithoutScope 保留「旧全见」语义）。
	// New 缺省 true（fail-closed），run.go 从 conf 显式注入。
	isolation bool
	// anonScope 无 token 匿名身份解析（SetAnonScope 注入；签名纯字符串，装配处
	// 可直传 service.AnonIdentity——hertz 类型留在本包）。nil=裸 ctx（default 桶）。
	anonScope func(clientID, ip string) string
	// accessResolver 个人访问密钥解析（0.14.0；SetAccessTokenResolver 注入）：
	// 明文 → 持有人 + 当前角色。nil=未装配（带 bqpat_ 前缀一律按无效处理）。
	accessResolver func(ctx context.Context, token string) (username, role string, ok bool)
}

// New 构造并初始化 ekit 全局 JWT 状态（签发与中间件校验共用同一 secret）。
// 初始化无条件执行：auth.enabled=false（不强制登录）时 UserSvc 的登录/注册签发
// 同样依赖全局态，不能只在强制鉴权下可用。
func New(cfg Config) *Authenticator {
	a := &Authenticator{enabled: cfg.Enabled, user: cfg.User, secret: []byte(cfg.JWTSecret), isolation: true}
	jwtmw.JWTAuth(
		jwtmw.WithJWTSecret([]byte(cfg.JWTSecret)),
		jwtmw.WithJWTTimeout(cfg.TokenTTL),
	)
	return a
}

// Enabled 是否强制鉴权。
func (a *Authenticator) Enabled() bool { return a.enabled }

// Mint 签发 token（dev 便利入口；含 role 时写 role claim，空=旧语义无 claim）。
func (a *Authenticator) Mint(user string) (string, error) {
	return a.MintWithRole(user, "")
}

// MintWithRole 签发带角色的 token（登录/注册签发走此入口；role 空=不写 claim，
// 旧 CLI mint 的 token 无 claim——校验侧按 admin 降级，运维本人语义）。
func (a *Authenticator) MintWithRole(user, role string) (string, error) {
	claims := jwt.MapClaims{"sub": user}
	if role != "" {
		claims["role"] = role
	}
	return jwtmw.JWTGenerateToken(claims)
}

// shareReaderAllowPrefixes 分享 token 的**只读白名单**（路径前缀）。
//
// 为什么在中间件层收口（2026-10-23 安全评测 P1）：分享 token 的范围此前靠 handler 里
// 30 处 `blockedShareReader` **逐个 opt-in** 拦——**新增端点默认漏**（实测 21 个端点
// 既无该 opt-in、也无 requireLogin/requireAdmin；分享 token 在中间件里是完全合法的
// Bearer，签名/exp/sub 都过 ⇒ 分享链接持有者能读到平台面数据）。
//
// 下沉到中间件 ⇒ 白名单**默认拒绝**（不在清单内一律 403）；handler 层的 30 处 opt-in
// 保留作纵深。白名单只含「被分享的会话及其附属读面」：会话详情/事件/产物/溢出存档、
// 案例报告、钉住该会话的审批单、分享 resolve 自身。
var shareReaderAllowPrefixes = []string{
	"/api/v1/sessions/",
	"/api/v1/cases/",
	"/api/v1/approvals/",
	"/api/v1/shares/",
}

// shareReaderPathAllowed 分享 token 可否访问该路径（**只读**）。
//
// 方法白名单 = GET/HEAD：写面（注入/取消/改模式/决策审批…）一律拒——「分享可见≠可写」
// 的授权语义在 manageGuard（CanManage 不豁免分享）里也有一道，这里是路径面。
func shareReaderPathAllowed(path, method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
	default:
		return false
	}
	for _, pre := range shareReaderAllowPrefixes {
		if path == pre || strings.HasPrefix(path, pre) {
			return true
		}
	}
	return false
}

// shareReaderBlocked 分享 token 越界 → 403。
func shareReaderBlocked(c *app.RequestContext) bool {
	// hertz v0.10.6 的 RequestContext.Get 返回 (value, exists) 两个值——单值断言
	// 编译不过（多次值表达式不能作类型断言的操作数），拆成两步。
	v, _ := c.Get(ShareSessionContextKey)
	ss, _ := v.(string)
	if ss == "" {
		return false // 非分享主体
	}
	if shareReaderPathAllowed(string(c.Request.URI().Path()), string(c.Request.Method())) {
		return false
	}
	mw.ErrorResp(c, 403, "分享链接只读：仅可读取被分享的会话")
	return true
}

// Middleware 返回认证中间件（disabled 时透传但宽容解析 Bearer 注入身份；enabled 时
// 匿名前缀放行，其余强制 Bearer JWT）。校验在 bianque 侧自行完成（ekit JWTParse 同一
// secret 同一语义）：校验通过即把 sub/role 注入上下文，handler 不再依赖 hertz-contrib
// 中间件的内部存储取身份。
//
// ⚠️ 刻意不换 oekit/middleware.BearerTokenAuth/identity（批732 重裁定钉死）。
// 复核 2026-12-11（批732 双议题落地核验）：原三条前提**已在 mw v0.27.0 全部闭合**
// （middleware#356：①verifier 细节透传 ②WithAuthTolerant 可选认证 ③StatusCode()
// 状态码面），但迁移评估撞上**第四缺口**——框架步骤 5/7 只注入自己的 Subject、
// 无「验证后改写 ctx」钩子，本文件的 tenantCtx（批733 隔离面作用域值）进不了
// 下游 ctx（verifier 只出 Subject 不出 ctx；wrapper 预验=同一凭据双跑）。已提
// oekit/middleware#424（WithAuthContextEnricher），**#424 落地前维持现状**，
// 落地后按「verifier 承担凭据+域规则 / enricher 承担作用域注入」收编即迁：
//
//	1.（已闭）固定文案丢诊断 → #356① %w 细节透传；
//	2.（已闭）容错无等价物 → #356② WithAuthTolerant；
//	3.（已闭）缺 exp 返 400 破钉 → #356③ StatusCode() 窄接口。
//
// 框架的「单一校验源」原则已采纳 = admit() 抽出两分支共用（本文件下方）。
func (a *Authenticator) Middleware() app.HandlerFunc {
	if !a.enabled {
		return func(ctx context.Context, c *app.RequestContext) {
			// 不强制登录模式：有 Bearer 就解析（成功注入身份供隔离面用），失败按匿名放行。
			scoped := false
			if token, ok := strings.CutPrefix(string(c.GetHeader("Authorization")), "Bearer "); ok && token != "" {
				if strings.HasPrefix(token, AccessTokenPrefix) {
					if user, role := a.resolveAccess(ctx, token); user != "" {
						c.Set(OperatorContextKey, user)
						c.Set(RoleContextKey, role)
						c.Set(AuthMethodContextKey, AuthMethodAccessToken)
						ctx = a.tenantCtx(ctx, c, user, role)
						scoped = true
					}
				} else if claims, err := jwtmw.JWTParse(token); err == nil && claims["exp"] != nil {
					if sub, _ := claims["sub"].(string); sub != "" {
						nctx, ok := a.admit(ctx, c, claims, sub)
						if !ok {
							return
						}
						ctx = nctx
						scoped = true
					}
				}
			}
			// 无 token（或解析失败）按匿名桶注入：与 viewerOf 兜底同一锚点格式
			//（anon:<client-id|ip>）——隔离语义与旧「viewerOf 显式传 anon creator」一致。
			if !scoped && a.anonScope != nil {
				if id := a.anonScope(string(c.GetHeader("X-Client-ID")), c.ClientIP()); id != "" {
					ctx = tenant.NewContext(ctx, id)
				}
			}
			if shareReaderBlocked(c) {
				return
			}
			c.Next(ctx)
		}
	}
	return func(ctx context.Context, c *app.RequestContext) {
		p := string(c.Request.URI().Path())
		for _, pre := range anonymousPrefixes {
			// 归一后匹配：/console（目录）与 /api/v1/shares/（自带尾斜杠）两种形态都要
			// 命中子路径，且不把 /consolefoo、/healthz 等碰撞路径误放行（安全批 2026-09-22
			// 修复：尾斜杠前缀 × HasPrefix(pre+"/") 组合下分享 resolve 永远 401——auth 开启
			// 才触发的潜伏 bug，生产开鉴权后首日暴露）。
			base := strings.TrimSuffix(pre, "/")
			if p == base || strings.HasPrefix(p, base+"/") {
				// 匿名前缀 = 鉴权前公开面（分享 resolve/oauth 回调/控制台静态）：
				// WithoutScope——此面无身份可言，可见性由 service 守卫钉死（分享
				// token 匹配 + canView 的 share_session claim 绑定）。tenant 谓词若
				// 罩这里，分享 resolve 查 share 行会被 default 桶打空（批733）。
				c.Next(tenant.WithoutScope(ctx))
				return
			}
		}
		authHeader := string(c.GetHeader("Authorization"))
		token, ok := strings.CutPrefix(authHeader, "Bearer ")
		if !ok || token == "" {
			unauthorized(c, "缺少 Bearer token")
			return
		}
		// 个人访问密钥（0.14.0）：bqpat_ 前缀不走 JWT 解析；解析器返回**当前**角色，
		// 过期/撤销/停用/改密后一律 401。强制改密闸与 JWT 同款。
		if strings.HasPrefix(token, AccessTokenPrefix) {
			user, role := a.resolveAccess(ctx, token)
			if user == "" {
				unauthorized(c, "访问密钥无效或已过期")
				return
			}
			if a.mustChangeBlocked(user, p) {
				mw.ErrorResp(c, 403, "必须先修改初始密码")
				return
			}
			c.Set(OperatorContextKey, user)
			c.Set(RoleContextKey, role)
			c.Set(AuthMethodContextKey, AuthMethodAccessToken)
			c.Next(a.tenantCtx(ctx, c, user, role))
			return
		}
		claims, err := jwtmw.JWTParse(token)
		if err != nil {
			unauthorized(c, "token 无效: "+err.Error())
			return
		}
		if _, hasExp := claims["exp"]; !hasExp {
			// 无过期时间的 token 一律拒绝（fail-closed；Mint 签发会自动注入 exp）。
			mw.ErrorResp(c, 400, "token 缺少 exp claim")
			return
		}
		sub, _ := claims["sub"].(string)
		if sub == "" {
			sub = a.user
		}
		nctx, ok := a.admit(ctx, c, claims, sub)
		if !ok {
			return
		}
		if shareReaderBlocked(c) {
			return
		}
		c.Next(nctx)
	}
}

// admit 落地一个**已解析且已定主体**的 claims：角色解析 → 停用档 / 令牌代次 / 改密闸
// 三道闸 → 三键注入。返回 false 表示已写出拒绝响应，调用方不得再 c.Next。
//
// 容错与启用两条中间件路径共用——此前两分支逐字各持一份（批732 重裁定 identity
// 采纳面时顺带收编：单一校验源）。两分支的差异只在 admit **之前**（容错=解析失败
// 按匿名放行、无 sub 不回落；启用=缺/坏 token 即拒、无 sub 回落配置账号）。
func (a *Authenticator) admit(ctx context.Context, c *app.RequestContext, claims jwt.MapClaims, sub string) (context.Context, bool) {
	claimRole := roleOf(claims, a.user)
	role := a.resolveRole(sub, claimRole)
	// 停用档：账号已作废 ⇒ token 即刻失效（不等 TTL）。
	if role == RoleDisabled {
		unauthorized(c, "账户已停用")
		return ctx, false
	}
	// 令牌代次对账（批次四百四十三）：改密/停用等安全事件递增代次 ⇒
	// 该账号**所有**存量 token 一次性作废（不等 TTL 到期）。
	if a.tokenRevoked != nil && a.tokenRevoked(sub, claimRole, claimEpochOf(claims)) {
		unauthorized(c, "登录态已失效（凭据或权限已变更，请重新登录）")
		return ctx, false
	}
	if a.mustChangeBlocked(sub, string(c.Request.URI().Path())) {
		mw.ErrorResp(c, 403, "必须先修改初始密码")
		return ctx, false
	}
	c.Set(OperatorContextKey, sub)
	c.Set(RoleContextKey, role)
	c.Set(AuthMethodContextKey, AuthMethodJWT)
	setShareSession(c, claims)
	return a.tenantCtx(ctx, c, sub, role), true
}

// resolveAccess 访问密钥解析（nil 解析器/无效/停用档一律空串）。
func (a *Authenticator) resolveAccess(ctx context.Context, token string) (string, string) {
	if a.accessResolver == nil {
		return "", ""
	}
	user, role, ok := a.accessResolver(ctx, token)
	if !ok || user == "" || role == "" || role == RoleDisabled {
		return "", ""
	}
	return user, role
}

// tenantCtx 按请求身份产出 tenant 谓词的 ctx（批733；gormx/tenant 回调读它）：
//   - isolation 关 → WithoutScope（保留 conf auth.isolation「关=旧全见」语义）；
//   - admin → WithoutScope（此前「admin 刻意传空 creator 看全部」的显式化）；
//   - 分享主体（share_session claim）→ WithoutScope（可见性由 canView 四层守卫的
//     claim 绑定钉死，批160 语义保持；谓词会把分享读者锁进 "share-reader" 桶零行）；
//   - 登录主体 → creator 桶 = operator sub；
//   - 无 token → anonScope 闭包（anon:<cid|ip> 桶；容错模式无 token 请求的隔离
//     与旧「viewerOf 显式传 anon creator」同口径）。
func (a *Authenticator) tenantCtx(ctx context.Context, c *app.RequestContext, sub, role string) context.Context {
	if !a.isolation || role == RoleAdmin {
		return tenant.WithoutScope(ctx)
	}
	v, _ := c.Get(ShareSessionContextKey)
	if ss, _ := v.(string); ss != "" {
		return tenant.WithoutScope(ctx)
	}
	if sub != "" {
		return tenant.NewContext(ctx, sub)
	}
	if a.anonScope != nil {
		if id := a.anonScope(string(c.GetHeader("X-Client-ID")), c.ClientIP()); id != "" {
			return tenant.NewContext(ctx, id)
		}
	}
	// 全无（匿名且未配 anonScope）：显式落 default 桶。gormx v0.22 起 ctx 无租户
	// 声明即 ErrNoTenant fail-closed（不再静默回落 Default），此处不显式声明会把
	// 容错模式请求全部查询炸掉；NewContext(ctx, Default) 保持旧「裸 ctx=default 桶」
	// 的可观察行为。
	return tenant.NewContext(ctx, tenant.Default)
}

// SetTenantIsolation 注入隔离开关（conf auth.isolation；run.go 装配期一次）。
func (a *Authenticator) SetTenantIsolation(v bool) { a.isolation = v }

// SetAnonScope 注入无 token 匿名身份解析（容错模式无 token 请求进 anon 桶；
// 装配处直传 service.AnonIdentity 即可）。
func (a *Authenticator) SetAnonScope(fn func(clientID, ip string) string) {
	a.anonScope = fn
}

// setShareSession 分享 JWT 的 share_session claim 注入（claim 缺省不注入，读侧空串
// 即非分享主体）。两条中间件路径（enabled/tolerant）共用。
func setShareSession(c *app.RequestContext, claims jwt.MapClaims) {
	if ss, _ := claims["share_session"].(string); ss != "" {
		c.Set(ShareSessionContextKey, ss)
	}
}

// roleOf 角色解析：claim 缺失/空按 anonymous 收敛（宁紧勿松——无 role 的 token 不再
// 天然是 admin；运维 CLI mint 自 2026-09 安全批起显式写 role=admin）。claim 值不在
// 词表内同样按匿名收敛。
func roleOf(claims jwt.MapClaims, fallbackUser string) string {
	r, _ := claims["role"].(string)
	switch r {
	case RoleAdmin, RoleUser, RoleViewer, RoleAnonymous:
		return r
	default:
		return RoleAnonymous
	}
}

// SetRoleOverride 注入角色对账覆盖（批次二百七十二 即时吊销面；run.go 装配期一次）。
func (a *Authenticator) SetRoleOverride(fn func(username, claimRole string) string) {
	a.roleOverride = fn
}

// SetTokenRevokedChecker 注入令牌作废判定（批次四百四十三：全量吊销面）。
//
// 入参含 claimRole：匿名 claim（分享 token / CLI mint）**不参与**代次对账——分享链接
// 是 URL 凭据不是身份，若也查代次，则「恰好存在一个同名账号」会把分享链接误杀。
func (a *Authenticator) SetTokenRevokedChecker(fn func(username, claimRole string, claimEpoch int64) bool) {
	a.tokenRevoked = fn
}

// SetMustChangeChecker 注入强制改密判定（批次四百四十三：初始口令治理）。
//
// 判定面在服务层（账号行有 must_change_password 标志）；nil=不检查。
func (a *Authenticator) SetMustChangeChecker(fn func(username string) bool) {
	a.mustChangePwd = fn
}

// SetAccessTokenResolver 注入个人访问密钥解析（0.14.0）。
//
// 约定：明文 → 持有人 + **当前**角色；无效（不存在/撤销/过期/停用/代次失配）
// 返回 ok=false。实现方负责 fail-closed（DB 故障=无效）。
func (a *Authenticator) SetAccessTokenResolver(fn func(ctx context.Context, token string) (username, role string, ok bool)) {
	a.accessResolver = fn
}

// mustChangeAllowedPaths 强制改密期间**允许**的路径（改密自身 + 查自己身份）。
// 其余 API 一律 403——「提示用户改密」不等于「强制用户改密」。
var mustChangeAllowedPaths = []string{
	"/api/v1/auth/password",
	"/api/v1/auth/me",
}

// mustChangeBlocked 强制改密判定（路径面 + 角色面）：命中允许路径 ⇒ 放行。
func (a *Authenticator) mustChangeBlocked(username, path string) bool {
	if a.mustChangePwd == nil || username == "" {
		return false
	}
	for _, p := range mustChangeAllowedPaths {
		if path == p || strings.HasPrefix(path, p+"/") {
			return false
		}
	}
	return a.mustChangePwd(username)
}

// claimEpochOf 读 token 的代次 claim（缺省 0——存量 token 无此 claim）。
func claimEpochOf(claims jwt.MapClaims) int64 {
	switch v := claims["epoch"].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	case json.Number:
		n, _ := v.Int64()
		return n
	default:
		return 0
	}
}

// resolveRole 角色解析收口（两条中间件路径共用）：claim 词表校验后过覆盖对账。
// 已删账号/DB 故障的降级语义在覆盖实现侧（service.UserSvc.ResolveRole：erased 匿名化
// 改名后查无此人=收敛 anonymous；DB 抖动 fail-open 按 claim——对账不可得不让抖动全员掉线）。
func (a *Authenticator) resolveRole(sub, claimRole string) string {
	if a.roleOverride == nil || sub == "" {
		return claimRole
	}
	return a.roleOverride(sub, claimRole)
}

// unauthorized 401 落地（与业务响应同一 ekit 信封）；不调 c.Next 即终止后续链路。
func unauthorized(c *app.RequestContext, msg string) {
	mw.ErrorResp(c, 401, msg)
}
