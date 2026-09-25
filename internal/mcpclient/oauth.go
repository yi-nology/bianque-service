// MCP OAuth2 授权管理（批次五十六 C，对标 ZCode oauth-interactive：事务 TTL +
// state CSRF 对账 + token 持久化）。形态裁定：授权码+PKCE，浏览器环节由控制台
// 承担——bianque 是无头服务端，ZCode 的本地 loopback 回调不适用，回调落在平台
// 固定端点 /api/v1/mcp/oauth/callback。
//
// 流程：建连/探活遇 client.OAuthAuthorizationRequiredError（401 触发，errors.As
// 穿透池包装）→ HandleAuthRequired 生成 state+PKCE 并经 handler.GetAuthorizationURL
// 产出授权 URL（挂授权单，5min TTL）→ 管理员浏览器完成 IdP 登录 → 回调端点
// CompleteCallback 做 state 对账 + handler.ProcessAuthorizationResponse（token 经
// TokenStore 落库，密封加密）→ 重新建连即带 Bearer（handler.GetAuthorizationHeader
// 自动续期 refresh_token）。
//
// 授权单存进程内存：handler 持 transport 状态不可序列化，cluster 多副本需会话粘性
// 或共享授权单（现版本单副本语义，cluster 部署的 OAuth server 授权请求可能落到
// 无授权单副本——回调报「授权单不存在」，重新发起即可）。
package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// OAuthTTL 授权单有效期（对标 ZCode oauth-interactive 事务 5min TTL）。
const OAuthTTL = 5 * time.Minute

// oauthPending 单笔待完成授权：handler 独立于连接存活（config+httpClient+元数据
// 缓存），连接 Close 不影响 ProcessAuthorizationResponse 的 token 交换。
type oauthPending struct {
	server   string
	state    string
	handler  *transport.OAuthHandler
	verifier string
	expires  time.Time
}

// OAuthManager 授权单登记与回调完成。并发安全。
type OAuthManager struct {
	mu      sync.Mutex
	pending map[string]*oauthPending                 // state → 单
	bySrv   map[string]string                        // server → state（未过期授权单复用）
	events  func(typ string, payload map[string]any) // 事件钩子（可 nil）
	now     func() time.Time
}

// NewOAuthManager 构造（events 可 nil——不发 mcp_oauth_required 事件）。
func NewOAuthManager(events func(typ string, payload map[string]any)) *OAuthManager {
	return &OAuthManager{
		pending: map[string]*oauthPending{},
		bySrv:   map[string]string{},
		events:  events,
		now:     time.Now,
	}
}

// HandleAuthRequired 识别 OAuth 授权必需错误并（复用或新建）授权单，返回授权 URL。
// 非 OAuth 错误返回 handled=false。URL 生成失败（元数据不可达等）按未处理返回——
// 状态面保持 failed 原语义。
func (m *OAuthManager) HandleAuthRequired(server string, err error) (string, bool) {
	var oerr *client.OAuthAuthorizationRequiredError
	if !errors.As(err, &oerr) || oerr.Handler == nil {
		return "", false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gc()
	if state, ok := m.bySrv[server]; ok {
		if p := m.pending[state]; p != nil && p.expires.After(m.now()) {
			// 复用未过期授权单：URL 与 state 不变（页面刷新不重放授权流）。
			return m.url(context.Background(), p)
		}
		delete(m.pending, state)
		delete(m.bySrv, server)
	}
	state, err := transport.GenerateState()
	if err != nil {
		return "", false
	}
	verifier, err := transport.GenerateCodeVerifier()
	if err != nil {
		return "", false
	}
	p := &oauthPending{
		server:   server,
		state:    state,
		handler:  oerr.Handler,
		verifier: verifier,
		expires:  m.now().Add(OAuthTTL),
	}
	m.pending[state] = p
	m.bySrv[server] = state
	url, ok := m.url(context.Background(), p)
	if ok && m.events != nil {
		m.events("mcp_oauth_required", map[string]any{"server": server})
	}
	return url, ok
}

// url 生成授权 URL（PKCE S256；handler.SetExpectedState 在 GetAuthorizationURL
// 内部落账——state 对账由 ProcessAuthorizationResponse 承担，此处不再记一份）。
func (m *OAuthManager) url(ctx context.Context, p *oauthPending) (string, bool) {
	challenge := transport.GenerateCodeChallenge(p.verifier)
	u, err := p.handler.GetAuthorizationURL(ctx, p.state, challenge)
	if err != nil {
		return "", false
	}
	return u, true
}

// PendingURL 查询 server 的在途授权 URL（无在途单返回空）。
func (m *OAuthManager) PendingURL(server string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gc()
	if state, ok := m.bySrv[server]; ok {
		if p := m.pending[state]; p != nil && p.expires.After(m.now()) {
			u, ok := m.url(context.Background(), p)
			if ok {
				return u
			}
		}
	}
	return ""
}

// CompleteCallback 回调落点：state 对账 → PKCE token 交换（token 经 TokenStore 落库）
// → 授权单核销。返回完成的 server 名（事件与页面提示用）。
func (m *OAuthManager) CompleteCallback(ctx context.Context, code, state string) (string, error) {
	m.mu.Lock()
	p, ok := m.pending[state]
	if !ok {
		m.mu.Unlock()
		return "", fmt.Errorf("授权单不存在或已过期（5 分钟有效），请重新发起授权")
	}
	if p.expires.Before(m.now()) {
		delete(m.pending, state)
		delete(m.bySrv, p.server)
		m.mu.Unlock()
		return "", fmt.Errorf("授权单已过期，请重新发起授权")
	}
	// 先核销再交换——ProcessAuthorizationResponse 内部亦校验并清空 expectedState，
	// 双保险防重放；失败即整单作废重发起（避免半完成态卡住状态面）。
	delete(m.pending, state)
	delete(m.bySrv, p.server)
	m.mu.Unlock()

	if err := p.handler.ProcessAuthorizationResponse(ctx, code, state, p.verifier); err != nil {
		return p.server, fmt.Errorf("授权码交换失败: %w", err)
	}
	if m.events != nil {
		m.events("mcp_oauth_authorized", map[string]any{"server": p.server})
	}
	return p.server, nil
}

// gc 过期单清扫（持锁调用）。
func (m *OAuthManager) gc() {
	now := m.now()
	for state, p := range m.pending {
		if p.expires.Before(now) {
			delete(m.pending, state)
			if m.bySrv[p.server] == state {
				delete(m.bySrv, p.server)
			}
		}
	}
}

// ── 密封 DB TokenStore ──

// oauthTokenKeyPrefix bq_setting 键前缀（value=密封 JSON；per-server 一键）。
const oauthTokenKeyPrefix = "mcp_oauth_token:"

// NewSealedTokenStore mcp-go transport.TokenStore 的 DB 密封实现工厂：token 序列化
// 后过 credentials.MasterKey 密封落 bq_setting（对标 ZCode 共享凭据文件+generation
// 防 ABA 的简化形态——单行 upsert 天然免并发写撕列）。重 dial 构造新实例读同一行，
// 授权态跨连接存活。
func NewSealedTokenStore(db *gorm.DB, key *credentials.MasterKey, server string) transport.TokenStore {
	return &sealedTokenStore{db: db, key: key, server: server}
}

type sealedTokenStore struct {
	db     *gorm.DB
	key    *credentials.MasterKey
	server string
}

// GetToken 读回 token（无/解封失败 → transport.ErrNoToken，触发标准授权路径——
// 不区分「没授权过」与「密钥轮换解不开」，后者按未授权处理最保守）。
func (s *sealedTokenStore) GetToken(ctx context.Context) (*transport.Token, error) {
	enc, err := repo.GetSetting(ctx, s.db, oauthTokenKeyPrefix+s.server)
	if err != nil || enc == "" {
		return nil, transport.ErrNoToken
	}
	pt, err := s.key.Open("mcp_oauth", s.server, enc)
	if err != nil {
		return nil, transport.ErrNoToken
	}
	var tok transport.Token
	if err := json.Unmarshal(pt, &tok); err != nil {
		return nil, transport.ErrNoToken
	}
	return &tok, nil
}

// SaveToken 密封落库（PutSetting upsert）。
func (s *sealedTokenStore) SaveToken(ctx context.Context, tok *transport.Token) error {
	pt, err := json.Marshal(tok)
	if err != nil {
		return err
	}
	enc, err := s.key.Seal("mcp_oauth", s.server, pt)
	if err != nil {
		return err
	}
	return repo.PutSetting(ctx, s.db, oauthTokenKeyPrefix+s.server, enc)
}
