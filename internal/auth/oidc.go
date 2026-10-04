// oidc.go — OIDC 登录客户端（批次九十二，G2a；authorization code + PKCE S256 +
// RS256 JWKS 验签）。与 auth.go 的 JWT 中间件面解耦：本文件只管「IdP 往来」——发现
// 文档、JWKS、code 交换、ID token 校验；账号映射/签发在 UserSvc.LoginOidc。
//
// 治理口径：三要素（issuer/client_id/client_secret）任一空=整体关闭（零行为）。
// flow state 进程内 map（TTL 10min + 惰性 GC）——cluster 多副本下回调可能落到另一副
// 本，跨副本共享 state 为 Phase③ 待办（与事件扇出 NATS 化同批）；单机/粘性代理形态
// 不受影响。redirect_uri 由调用方按请求 scheme+host 现场推导（反向代理须透传 Host）。
package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v4"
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

func (c OidcConfig) scopes() []string {
	if len(c.Scopes) > 0 {
		return c.Scopes
	}
	return []string{"openid", "profile", "email"} // OIDC 语义最小集
}

// ConsoleRedirect 回调落回的前端地址（缺省 /console/）。
func (c OidcConfig) ConsoleRedirectURL() string {
	if c.ConsoleRedirect != "" {
		return c.ConsoleRedirect
	}
	return "/console/"
}

func (c OidcConfig) usernameClaim() string {
	if c.UsernameClaim != "" {
		return c.UsernameClaim
	}
	return "preferred_username"
}

// discoveryDoc OIDC 发现文档子集（.well-known/openid-configuration）。
type discoveryDoc struct {
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
	Issuer                string `json:"issuer"`
}

// oidcFlow 一次登录流转的服务端态（state → nonce/PKCE/会话收编锚点）。
type oidcFlow struct {
	Nonce     string
	Verifier  string
	ClientID  string
	CreatedAt time.Time
}

// oidcFlowTTL 流转态有效期（授权页停留上限；过期即 state 作废）。
const (
	oidcFlowTTL   = 10 * time.Minute
	oidcDiscoTTL  = 10 * time.Minute
	oidcJWKSTTL   = time.Hour
	oidcRandomHex = 32 // state/nonce 16B、verifier 32B（hex 64 字符，PKCE 43-128 合规）
)

// OidcClient IdP 往来客户端（并发安全；discovery/JWKS 进程内缓存）。
type OidcClient struct {
	cfg  OidcConfig
	http *http.Client

	mu      sync.Mutex
	disco   *discoveryDoc
	discoAt time.Time
	keys    map[string]*rsa.PublicKey
	keysAt  time.Time
	flows   map[string]oidcFlow
}

// NewOidcClient 构造；不拨网（首次 Begin/Complete 惰性发现）。
func NewOidcClient(cfg OidcConfig) *OidcClient {
	return &OidcClient{
		cfg:   cfg,
		http:  &http.Client{Timeout: 10 * time.Second},
		keys:  map[string]*rsa.PublicKey{},
		flows: map[string]oidcFlow{},
	}
}

// Enabled 透传配置开关（handler 404 与登录页渲染判据）。
func (c *OidcClient) Enabled() bool { return c.cfg.Enabled() }

// ConsoleRedirect 回调成功后落回的前端地址。
func (c *OidcClient) ConsoleRedirect() string { return c.cfg.ConsoleRedirectURL() }

// randomHex 密码学随机 hex。
func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("系统熵源故障: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// discover 拉取+缓存发现文档（issuer 精确匹配校验——发现文档伪造/混包防线）。
func (c *OidcClient) discover(ctx context.Context) (*discoveryDoc, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.disco != nil && time.Since(c.discoAt) < oidcDiscoTTL {
		return c.disco, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		strings.TrimSuffix(c.cfg.Issuer, "/")+"/.well-known/openid-configuration", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("发现文档拉取失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("发现文档响应 %d", resp.StatusCode)
	}
	var doc discoveryDoc
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil {
		return nil, fmt.Errorf("发现文档解析失败: %w", err)
	}
	if doc.AuthorizationEndpoint == "" || doc.TokenEndpoint == "" || doc.JWKSURI == "" {
		return nil, errors.New("发现文档缺必要端点（authorization/token/jwks）")
	}
	if doc.Issuer != "" && doc.Issuer != c.cfg.Issuer {
		return nil, fmt.Errorf("发现文档 issuer 不匹配: %q", doc.Issuer)
	}
	c.disco, c.discoAt = &doc, time.Now()
	return c.disco, nil
}

// jwksKey 取验签公钥（kid→RSA；TTL 缓存；force=未知 kid 时强制刷新一次——IdP 密钥轮换）。
func (c *OidcClient) jwksKey(ctx context.Context, kid string, force bool) (*rsa.PublicKey, error) {
	c.mu.Lock()
	if !force && time.Since(c.keysAt) < oidcJWKSTTL {
		k := c.keys[kid]
		c.mu.Unlock()
		if k != nil {
			return k, nil
		}
		return nil, fmt.Errorf("JWKS 无 kid %q", kid)
	}
	c.mu.Unlock()
	doc, err := c.discover(ctx)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, doc.JWKSURI, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("JWKS 拉取失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("JWKS 响应 %d", resp.StatusCode)
	}
	var set struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&set); err != nil {
		return nil, fmt.Errorf("JWKS 解析失败: %w", err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.keys = map[string]*rsa.PublicKey{}
	c.keysAt = time.Now()
	for _, k := range set.Keys {
		if k.Kty != "RSA" {
			continue
		}
		n, err1 := base64.RawURLEncoding.DecodeString(k.N)
		e, err2 := base64.RawURLEncoding.DecodeString(k.E)
		if err1 != nil || err2 != nil || len(e) > 4 {
			continue
		}
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n)}
		for _, b := range e {
			pub.E = pub.E<<8 | int(b)
		}
		c.keys[k.Kid] = pub
	}
	if key := c.keys[kid]; key != nil {
		return key, nil
	}
	return nil, fmt.Errorf("JWKS 无 kid %q", kid)
}

// BeginLogin 发起登录：生成 state/nonce/PKCE 并落流转态，返回 IdP 授权页 URL。
// redirectURI 由调用方按请求 scheme+host 传入（…/api/v1/auth/oidc/callback）；
// clientID（匿名期会话收编锚点）存服务端流转态，不经 IdP URL 外泄。
func (c *OidcClient) BeginLogin(ctx context.Context, redirectURI, clientID string) (string, error) {
	if !c.cfg.Enabled() {
		return "", ErrOidcDisabled
	}
	doc, err := c.discover(ctx)
	if err != nil {
		return "", err
	}
	verifier, err := randomHex(oidcRandomHex)
	if err != nil {
		return "", err
	}
	state, err := randomHex(16)
	if err != nil {
		return "", err
	}
	nonce, err := randomHex(16)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	c.mu.Lock()
	c.gcLocked()
	c.flows[state] = oidcFlow{Nonce: nonce, Verifier: verifier, ClientID: clientID, CreatedAt: time.Now()}
	c.mu.Unlock()
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {c.cfg.ClientID},
		"redirect_uri":          {redirectURI},
		"scope":                 {strings.Join(c.cfg.scopes(), " ")},
		"state":                 {state},
		"nonce":                 {nonce},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
	}
	return doc.AuthorizationEndpoint + "?" + q.Encode(), nil
}

// CompleteLogin 回调收口：state 对账（单次+TTL，防重放）→ code 换 token（PKCE
// verifier + 机密客户端凭据）→ ID token RS256/JWKS 验签（iss/aud/exp + nonce 对账）
// → (sub, username, clientID)。
func (c *OidcClient) CompleteLogin(ctx context.Context, code, state, redirectURI string) (sub, username, clientID string, groups []string, err error) {
	if !c.cfg.Enabled() {
		return "", "", "", nil, ErrOidcDisabled
	}
	c.mu.Lock()
	flow, ok := c.flows[state]
	if ok {
		delete(c.flows, state) // 单次消费：重放同一 state 直接落空
	}
	c.mu.Unlock()
	if !ok || time.Since(flow.CreatedAt) > oidcFlowTTL {
		return "", "", "", nil, errors.New("state 无效或已过期")
	}
	doc, err := c.discover(ctx)
	if err != nil {
		return "", "", "", nil, err
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {c.cfg.ClientID},
		"client_secret": {c.cfg.ClientSecret},
		"code_verifier": {flow.Verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, doc.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", "", nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", "", "", nil, fmt.Errorf("token 端点请求失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return "", "", "", nil, fmt.Errorf("token 端点响应 %d: %.200s", resp.StatusCode, body)
	}
	var tokResp struct {
		IDToken string `json:"id_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tokResp); err != nil || tokResp.IDToken == "" {
		return "", "", "", nil, errors.New("token 响应缺 id_token")
	}
	claims, err := c.parseIDToken(ctx, tokResp.IDToken, flow.Nonce)
	if err != nil {
		return "", "", "", nil, err
	}
	sub, _ = claims["sub"].(string)
	username, _ = claims[c.cfg.usernameClaim()].(string)
	if username == "" {
		username, _ = claims["email"].(string)
	}
	if username == "" {
		username = sub // IdP 不发账号 claim 时以 sub 兜底（本地呈现形态=技术账号名）
	}
	// groups claim（批次一百一十七团队同步源）：数组形态宽松解析，非字符串元素跳过。
	if raw, ok := claims["groups"].([]any); ok {
		for _, g := range raw {
			if gs, ok2 := g.(string); ok2 && gs != "" {
				groups = append(groups, gs)
			}
		}
	}
	return sub, username, flow.ClientID, groups, nil
}

// parseIDToken JWKS 验签 + 标准校验：RS256 强制、iss 精确、aud 含 client_id、exp 由
// jwt 库校验、nonce 对账（重放/混淆防线）。
func (c *OidcClient) parseIDToken(ctx context.Context, raw, nonce string) (jwt.MapClaims, error) {
	tok, err := jwt.NewParser(jwt.WithValidMethods([]string{"RS256"})).Parse(raw, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		key, kerr := c.jwksKey(ctx, kid, false)
		if kerr != nil {
			key, kerr = c.jwksKey(ctx, kid, true) // 未知 kid：IdP 可能刚轮换，强制刷新一次
		}
		return key, kerr
	})
	if err != nil {
		return nil, fmt.Errorf("id_token 校验失败: %w", err)
	}
	claims, ok := tok.Claims.(jwt.MapClaims)
	if !ok {
		return nil, errors.New("id_token claims 形态异常")
	}
	if iss, _ := claims["iss"].(string); iss != c.cfg.Issuer {
		return nil, fmt.Errorf("id_token iss 不匹配: %q", iss)
	}
	switch aud := claims["aud"].(type) {
	case string:
		if aud != c.cfg.ClientID {
			return nil, errors.New("id_token aud 不匹配")
		}
	case []any:
		okAud := false
		for _, a := range aud {
			if s, _ := a.(string); s == c.cfg.ClientID {
				okAud = true
				break
			}
		}
		if !okAud {
			return nil, errors.New("id_token aud 不匹配")
		}
	default:
		return nil, errors.New("id_token 缺 aud")
	}
	if n, _ := claims["nonce"].(string); n != nonce {
		return nil, errors.New("id_token nonce 不匹配")
	}
	return claims, nil
}

// gcLocked 清过期流转态（调用方持锁；惰性 GC 免后台协程）。
func (c *OidcClient) gcLocked() {
	now := time.Now()
	for k, f := range c.flows {
		if now.Sub(f.CreatedAt) > oidcFlowTTL {
			delete(c.flows, k)
		}
	}
}

// RandomHex 密码学随机 hex（跨包消费点：LoginOidc 建号口令种子等）。
func RandomHex(n int) (string, error) { return randomHex(n) }
