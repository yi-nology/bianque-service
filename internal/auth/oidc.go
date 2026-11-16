// oidc.go — OIDC 登录客户端（批次九十二，G2a；authorization code + PKCE S256 +
// RS256 JWKS 验签）。与 auth.go 的 JWT 中间件面解耦：本文件只管「IdP 往来」——发现
// 文档、JWKS、code 交换、ID token 校验；账号映射/签发在 UserSvc.LoginOidc。
//
// 治理口径：三要素（issuer/client_id/client_secret）任一空=整体关闭（零行为）。
// flow state 的**载体可注入**（批次五百八十二）：缺省走上游进程内 MemoryStateStore
// （单机/粘性代理形态行为不变）；多副本部署由装配面注入 DB 实现
// （repo.NewOidcFlowStore + WithOidcStateStore），关掉「A 副本发起、回调落 B 副本
// ⇒ ErrFlowInvalid」这个跨副本缺口（原为 Phase③ 待办，gopkg v0.3.0 的
// StateStore seam 就是为它开的）。redirect_uri 由调用方按请求 scheme+host 现场推导
// （反向代理须透传 Host）。
//
// ⭐ IdP 往来内核 = github.com/yi-nology/gopkg/oidc（gopkg#17 下沉自本文件，批次
// 五百七十八收编）：发现文档/JWKS 缓存、PKCE、code 交换、RS256 验签、state 单次
// 消费+TTL、nonce 对账全在上游。本包只剩**宿主产品面**：
//
//   - OidcConfig 平移（conf 的 auth.oidc 形态）与 ConsoleRedirect 落点；
//   - BeginLogin 的 `clientID` 参数语义澄清：它是**匿名期会话收编锚点**（不是
//     OIDC 客户端覆盖——授权 URL 用的恒是配置里的 ClientID），对应上游的
//     `anchor` / `Result.Anchor`，逐字原样往返；
//   - 哨兵翻译：上游 `ErrDisabled` → 本包 `ErrOidcDisabled`（handler 判据），
//     其余上游类型化哨兵（ErrFlowInvalid/ErrProvider/ErrIDToken/ErrUnknownKey）
//     **原样透出**——消费方可以 errors.Is 细分，不必匹配文本。
//
// 上游比本地更严的一处（正向）：id_token 缺 sub 直接拒绝（OIDC 的账号锚点必须
// 非空；旧版会带空 sub 进账号映射）。
package auth

import (
	"context"
	"errors"

	goidc "github.com/yi-nology/gopkg/oidc"
)

// ErrOidcDisabled OIDC 未配置（三要素缺一）。
var ErrOidcDisabled = errors.New("oidc 未配置")

// OidcConfig conf auth.oidc 的服务侧形态（装配期平移）。
type OidcConfig struct {
	Issuer          string
	ClientID        string
	ClientSecret    string
	Scopes          []string
	UsernameClaim   string
	AutoLink        bool
	ConsoleRedirect string
}

// Enabled 三要素齐才启用（任一空=关闭，零行为）。
func (c OidcConfig) Enabled() bool {
	return c.Issuer != "" && c.ClientID != "" && c.ClientSecret != ""
}

// ConsoleRedirectURL 回调落回的前端地址（缺省 /console/）。
func (c OidcConfig) ConsoleRedirectURL() string {
	if c.ConsoleRedirect != "" {
		return c.ConsoleRedirect
	}
	return "/console/"
}

// OidcClient IdP 往来客户端（内核=上游 Client；并发安全）。
type OidcClient struct {
	cfg   OidcConfig
	inner *goidc.Client
}

// OidcOption 装配期可选项（构造后不可变；不改变零参数构造的既有语义）。
type OidcOption func(*goidc.Config)

// WithOidcStateStore 注入 flow state 的**跨副本载体**（gopkg v0.3.0 的 StateStore
// seam，批次五百八十二）。缺省（不传）= 上游进程内 MemoryStateStore——单机/粘性
// 代理形态行为不变；多副本部署必须注入（DB 实现见 repo.NewOidcFlowStore）。
func WithOidcStateStore(s goidc.StateStore) OidcOption {
	return func(c *goidc.Config) { c.StateStore = s }
}

// NewOidcClient 构造；不拨网（首次 Begin/Complete 惰性发现）。
func NewOidcClient(cfg OidcConfig, opts ...OidcOption) *OidcClient {
	gc := goidc.Config{
		Issuer:        cfg.Issuer,
		ClientID:      cfg.ClientID,
		ClientSecret:  cfg.ClientSecret,
		Scopes:        cfg.Scopes,
		UsernameClaim: cfg.UsernameClaim,
	}
	for _, o := range opts {
		o(&gc)
	}
	return &OidcClient{cfg: cfg, inner: goidc.New(gc)}
}

// Enabled 透传配置开关（handler 404 与登录页渲染判据）。
func (c *OidcClient) Enabled() bool { return c.inner.Enabled() }

// ConsoleRedirect 回调成功后落回的前端地址。
func (c *OidcClient) ConsoleRedirect() string { return c.cfg.ConsoleRedirectURL() }

// BeginLogin 发起登录：生成 state/nonce/PKCE 并落流转态，返回 IdP 授权页 URL。
// redirectURI 由调用方按请求 scheme+host 传入（…/api/v1/auth/oidc/callback）；
// clientID（匿名期会话收编锚点）存服务端流转态，不经 IdP URL 外泄。
func (c *OidcClient) BeginLogin(ctx context.Context, redirectURI, clientID string) (string, error) {
	loc, err := c.inner.BeginLogin(ctx, redirectURI, clientID)
	if err != nil {
		return "", translateOidcErr(err)
	}
	return loc, nil
}

// CompleteLogin 回调收口：state 对账（单次+TTL，防重放）→ code 换 token（PKCE
// verifier + 机密客户端凭据）→ ID token RS256/JWKS 验签（iss/aud/exp + nonce 对账）
// → (sub, username, clientID, groups)。
func (c *OidcClient) CompleteLogin(ctx context.Context, code, state, redirectURI string) (sub, username, clientID string, groups []string, err error) {
	res, err := c.inner.CompleteLogin(ctx, code, state, redirectURI)
	if err != nil {
		return "", "", "", nil, translateOidcErr(err)
	}
	return res.Subject, res.Username, res.Anchor, res.Groups, nil
}

// translateOidcErr 上游哨兵 → 本包判据：**只翻译 disabled**（handler 靠本包哨兵
// 决定「未配置」面），其余保持上游类型化错误原样透出（判定面是 errors.Is）。
func translateOidcErr(err error) error {
	if errors.Is(err, goidc.ErrDisabled) {
		return ErrOidcDisabled
	}
	return err
}
