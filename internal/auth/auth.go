// Package auth D2 鉴权：JWT（HS256）。
// enabled=false（默认）时全部放行、operator=anonymous——Phase② 兼容；
// enabled=true 时 API 强制 Bearer token，校验通过后把 sub claim 注入请求上下文
// （c.Get(OperatorContextKey)）——审批 operator 自此取自 token 而非请求体（D-2：
// 审计身份不可由调用方自报）。
// /console /assets（控制台页面）、/health /ping /metrics（探活/抓取）匿名放行。
package auth

import (
	"context"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/golang-jwt/jwt/v4"

	mw "git.enjoye.top/enjoydream/ekit/middleware"
)

// OperatorContextKey 中间件注入操作者身份（JWT sub）的上下文键。
const OperatorContextKey = "bianque.operator"

// anonymousPrefixes 免鉴权前缀（控制台页面与静态资源匿名；探活/指标供基础设施抓取）。
// /favicon.ico：浏览器隐式请求不带 JWT，401 只会在控制台刷噪音（控制台 HTML 未引用图标）。
// /api/v1/alerts/webhook：自带凭据的机器面（Bearer webhook_token，handler 常量时间比对），
// Alertmanager 不会带 JWT——auth.enabled 下若不豁免，A2 告警面被 JWT 中间件整体 401。
var anonymousPrefixes = []string{"/console", "/assets", "/health", "/ping", "/metrics", "/favicon.ico",
	"/api/v1/alerts/webhook"}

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
func New(cfg Config) *Authenticator {
	a := &Authenticator{enabled: cfg.Enabled, user: cfg.User, secret: []byte(cfg.JWTSecret)}
	if cfg.Enabled {
		mw.JWTAuth(
			mw.WithJWTSecret([]byte(cfg.JWTSecret)),
			mw.WithJWTTimeout(cfg.TokenTTL),
		)
	}
	return a
}

// Enabled 是否强制鉴权。
func (a *Authenticator) Enabled() bool { return a.enabled }

// Mint 签发 token（dev 便利入口）。
func (a *Authenticator) Mint(user string) (string, error) {
	return mw.JWTGenerateToken(jwt.MapClaims{"sub": user})
}

// Middleware 返回认证中间件（disabled 时透传；enabled 时匿名前缀放行，其余强制 Bearer JWT）。
// 校验在 bianque 侧自行完成（ekit JWTParse 同一 secret 同一语义）：校验通过即把 sub 注入
// 上下文，handler 不再依赖 hertz-contrib 中间件的内部存储取身份。
func (a *Authenticator) Middleware() app.HandlerFunc {
	if !a.enabled {
		return func(ctx context.Context, c *app.RequestContext) {}
	}
	return func(ctx context.Context, c *app.RequestContext) {
		p := string(c.Request.URI().Path())
		for _, pre := range anonymousPrefixes {
			// 精确匹配或目录前缀：HasPrefix 会把 /consolefoo、/healthz 等碰撞路径误放行。
			if p == pre || strings.HasPrefix(p, pre+"/") {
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
		claims, err := mw.JWTParse(token)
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
		c.Next(ctx)
	}
}

// unauthorized 401 落地（与业务响应同一 ekit 信封）；不调 c.Next 即终止后续链路。
func unauthorized(c *app.RequestContext, msg string) {
	mw.ErrorResp(c, 401, msg)
}
