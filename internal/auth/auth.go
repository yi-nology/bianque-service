// Package auth D2 鉴权：JWT（HS256，复用 ekit middleware JWTAuth）。
// enabled=false（默认）时全部放行、operator=anonymous——Phase② 兼容；
// enabled=true 时 API 强制 Bearer token，审批 operator 取自 token 的 sub claim。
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

// anonymousPrefixes 免鉴权前缀（控制台页面与静态资源匿名；探活/指标供基础设施抓取）。
var anonymousPrefixes = []string{"/console", "/assets", "/health", "/ping", "/metrics"}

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
}

// New 构造并初始化 ekit 全局 JWT 状态（签发/校验共用同一 secret）。
func New(cfg Config) *Authenticator {
	a := &Authenticator{enabled: cfg.Enabled, user: cfg.User}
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

// Middleware 返回认证中间件（disabled 时透传；enabled 时匿名前缀放行）。
func (a *Authenticator) Middleware() app.HandlerFunc {
	if !a.enabled {
		return func(ctx context.Context, c *app.RequestContext) {}
	}
	inner := mw.JWTAuth()
	return func(ctx context.Context, c *app.RequestContext) {
		p := string(c.Request.URI().Path())
		for _, pre := range anonymousPrefixes {
			if strings.HasPrefix(p, pre) {
				c.Next(ctx)
				return
			}
		}
		inner(ctx, c)
	}
}
