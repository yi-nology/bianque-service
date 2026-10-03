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
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/golang-jwt/jwt/v4"

	mw "git.enjoye.top/enjoydream/ekit/middleware"
	jwtmw "git.enjoye.top/enjoydream/ekit/middleware/contrib"
)

// OperatorContextKey 中间件注入操作者身份（JWT sub）的上下文键。
const OperatorContextKey = "bianque.operator"

// RoleContextKey 中间件注入身份角色（JWT role claim）的上下文键。
const RoleContextKey = "bianque.role"

// 角色词表（role claim 值域；身份面单源）。
const (
	RoleAdmin     = "admin"
	RoleUser      = "user"
	RoleAnonymous = "anonymous"
)

// anonymousPrefixes 免鉴权前缀（控制台页面与静态资源匿名；探活/指标供基础设施抓取）。
// /favicon.ico：浏览器隐式请求不带 JWT，401 只会在控制台刷噪音（控制台 HTML 未引用图标）。
// /api/v1/alerts/webhook：自带凭据的机器面（Bearer webhook_token，handler 常量时间比对），
// Alertmanager 不会带 JWT——auth.enabled 下若不豁免，A2 告警面被 JWT 中间件整体 401。
// /api/v1/hooks/：同款自带凭据机器面（批次八十四事件源 Bearer 源密钥/HMAC 签名，handler
// 恒时比对）——豁免缺席使 authn 部署上事件源整体 401 不可达（批次一百一十二 A94d 实弹
// 抓出：A87 起存量，e2e 主实例 authn 关故从未显形）。
// /api/v1/auth/login|register：登录/注册本身即获取身份的入口（豁免防鸡生蛋）。
// /api/v1/shares/：只读分享 resolve 以 URL token 为凭据（匿名查看者的授权即 token 本身）。
// /api/v1/mcp/oauth/callback：IdP 302 回调落点是裸 GET 不带 Bearer（批次五十六 C）——
// CSRF 防护由 state 对账承担（单次+5min TTL+服务端持有 PKCE verifier），token 交换
// 需服务端凭据，匿名可见不构成风险。
var anonymousPrefixes = []string{"/console", "/assets", "/health", "/ping", "/metrics", "/favicon.ico",
	"/api/v1/alerts/webhook", "/api/v1/hooks/", "/api/v1/auth/login", "/api/v1/auth/register",
	"/api/v1/shares/", "/api/v1/mcp/oauth/callback", "/api/v1/auth/oidc/"}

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
}

// New 构造并初始化 ekit 全局 JWT 状态（签发与中间件校验共用同一 secret）。
// 初始化无条件执行：auth.enabled=false（不强制登录）时 UserSvc 的登录/注册签发
// 同样依赖全局态，不能只在强制鉴权下可用。
func New(cfg Config) *Authenticator {
	a := &Authenticator{enabled: cfg.Enabled, user: cfg.User, secret: []byte(cfg.JWTSecret)}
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

// Middleware 返回认证中间件（disabled 时透传但宽容解析 Bearer 注入身份；enabled 时
// 匿名前缀放行，其余强制 Bearer JWT）。校验在 bianque 侧自行完成（ekit JWTParse 同一
// secret 同一语义）：校验通过即把 sub/role 注入上下文，handler 不再依赖 hertz-contrib
// 中间件的内部存储取身份。
func (a *Authenticator) Middleware() app.HandlerFunc {
	if !a.enabled {
		return func(ctx context.Context, c *app.RequestContext) {
			// 不强制登录模式：有 Bearer 就解析（成功注入身份供隔离面用），失败按匿名放行。
			if token, ok := strings.CutPrefix(string(c.GetHeader("Authorization")), "Bearer "); ok && token != "" {
				if claims, err := jwtmw.JWTParse(token); err == nil && claims["exp"] != nil {
					sub, _ := claims["sub"].(string)
					if sub != "" {
						c.Set(OperatorContextKey, sub)
						c.Set(RoleContextKey, roleOf(claims, a.user))
					}
				}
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
			// 才触发的潜伏 bug，215 开鉴权后首日暴露）。
			base := strings.TrimSuffix(pre, "/")
			if p == base || strings.HasPrefix(p, base+"/") {
				c.Next(ctx)
				return
			}
		}
		authHeader := string(c.GetHeader("Authorization"))
		token, ok := strings.CutPrefix(authHeader, "Bearer ")
		if !ok || token == "" {
			unauthorized(c, "缺少 Bearer token")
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
		c.Set(OperatorContextKey, sub)
		c.Set(RoleContextKey, roleOf(claims, a.user))
		c.Next(ctx)
	}
}

// roleOf 角色解析：claim 缺失/空按 anonymous 收敛（宁紧勿松——无 role 的 token 不再
// 天然是 admin；运维 CLI mint 自 2026-09 安全批起显式写 role=admin）。claim 值不在
// 词表内同样按匿名收敛。
func roleOf(claims jwt.MapClaims, fallbackUser string) string {
	r, _ := claims["role"].(string)
	switch r {
	case RoleAdmin, RoleUser, RoleAnonymous:
		return r
	default:
		return RoleAnonymous
	}
}

// unauthorized 401 落地（与业务响应同一 ekit 信封）；不调 c.Next 即终止后续链路。
func unauthorized(c *app.RequestContext, msg string) {
	mw.ErrorResp(c, 401, msg)
}
