// oauthflow 凭证 OAuth2 授权码流引擎（批次一百九十七 R8）：实例键的 state 授权单
// （单次/5min TTL/CSRF 防护）+ PKCE S256 + code 交换 + refresh 续期。token 回写凭证实例
// secret 字段（Store.Update 合并语义：留空保不变），落库即 AES-GCM 密封——secret 红线
// （不进 LLM 上下文/事件/日志）由凭证平面整体继承。镜像 mcpclient OAuthManager 形态
// （批五十六 C）但 instance 键：MCP 面授权的是 MCP server，本面授权的是凭证实例。
package credentials

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	ekiencoding "github.com/oekit/pkg/encoding"
	ekiterrors "github.com/oekit/pkg/errors"

	ekituidgen "github.com/oekit/authx/uidgen"
)

// OAuth2TypeName 类型名（与 defs/oauth2.yaml metadata.name 对账；registry_test 计数钉两表一致）。
const OAuth2TypeName = "oauth2"

const (
	oauthStateTTL = 5 * time.Minute
	oauthGrace    = 10 * time.Minute // 刷新 sweep 的临近过期窗
)

// oauthPending 授权单（state 键，单次消费）。
type oauthPending struct {
	instance string
	verifier string
	expiry   time.Time
}

// Flow OAuth2 授权流引擎（组合根单例）。
type Flow struct {
	mu      sync.Mutex
	pending map[string]*oauthPending // state → 单
	byInst  map[string]string        // instance → state（重复点击「去授权」替换旧单）
	now     func() time.Time
	http    *http.Client
}

// NewFlow 构造（state TTL 与 MCP 面同参 5min）。
func NewFlow() *Flow {
	return &Flow{pending: map[string]*oauthPending{}, byInst: map[string]string{},
		now: time.Now, http: &http.Client{Timeout: 15 * time.Second}}
}

// AuthorizeURL 构造授权跳转 URL（控制台「去授权」→ 新窗跳 IdP）：state 入册（单次）
// + PKCE S256。redirectURI=平台固定回调端点。
func (f *Flow) AuthorizeURL(ctx context.Context, store *Store, instance, redirectURI string) (string, error) {
	row, err := store.Get(ctx, instance)
	if err != nil {
		return "", ekiterrors.Newf("凭证实例 %q 不存在", instance)
	}
	if row.Type != OAuth2TypeName {
		return "", ekiterrors.Newf("实例 %s 类型为 %s，授权流仅适用 %s 类型", instance, row.Type, OAuth2TypeName)
	}
	if !row.Enabled {
		return "", ekiterrors.Newf("实例 %s 已禁用", instance)
	}
	fields, err := store.DecryptFields(ctx, row)
	if err != nil {
		return "", ekiterrors.Wrap(err, "实例字段解密失败")
	}
	authorizeURL := strings.TrimSpace(fields["authorize_url"])
	clientID := strings.TrimSpace(fields["client_id"])
	if authorizeURL == "" || clientID == "" {
		return "", ekiterrors.Newf("实例 %s 缺 authorize_url/client_id 字段", instance)
	}
	// state/PKCE verifier 随机源（批次四百七十九收编 uidgen.RandomHex 单源）。
	state := ekituidgen.RandomHex(16)
	verifier := ekituidgen.RandomHex(24)
	// code_challenge = BASE64URL-ENCODE(SHA256(verifier))（RFC 7636 §4.2）：
	// RawURL = 无填充 URL 安全字母表，编码内核单源 = oekit/pkg/encoding。
	sum := sha256.Sum256([]byte(verifier))
	challenge := ekiencoding.Base64RawURLEncodeBytes(sum[:])

	f.mu.Lock()
	f.gcLocked()
	if old, ok := f.byInst[instance]; ok {
		delete(f.pending, old) // 旧单作废（重复点击不叠加）
	}
	f.pending[state] = &oauthPending{instance: instance, verifier: verifier, expiry: f.now().Add(oauthStateTTL)}
	f.byInst[instance] = state
	f.mu.Unlock()

	u, err := url.Parse(authorizeURL)
	if err != nil {
		return "", ekiterrors.Wrap(err, "authorize_url 非法")
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	if sc := strings.TrimSpace(fields["scopes"]); sc != "" {
		q.Set("scope", sc)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// CompleteExchange 回调落点：state 对账（单次）→ code 交换 → token 回写实例 secret 字段
// （Store.Update 合并语义：留空保不变——IdP 不轮换 refresh_token 时旧值保持）。
// 返回实例名（自动关闭页展示用）；错误细节只进日志由调用方承担。
func (f *Flow) CompleteExchange(ctx context.Context, store *Store, code, state, redirectURI string) (string, error) {
	if code == "" || state == "" {
		return "", ekiterrors.New("回调缺少 code/state")
	}
	f.mu.Lock()
	p, ok := f.pending[state]
	if ok {
		delete(f.pending, state) // 单次：对账即消费（过期同样消费）
		if f.byInst[p.instance] == state {
			delete(f.byInst, p.instance)
		}
	}
	f.mu.Unlock()
	if !ok {
		return "", ekiterrors.New("授权单不存在或已消费")
	}
	if f.now().After(p.expiry) {
		return "", ekiterrors.New("授权单已过期，请重新发起授权")
	}
	fields, err := f.exchange(ctx, store, p.instance, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {p.verifier},
	})
	if err != nil {
		return p.instance, err
	}
	if _, err := store.Update(ctx, p.instance, fields, nil); err != nil {
		return p.instance, ekiterrors.Wrap(err, "token 回写失败")
	}
	return p.instance, nil
}

// Refresh refresh_token 续期（刷新 sweep 消费）：无 refresh_token 明拒；IdP 不轮换时
// 旧 refresh_token 保持（Store.Update 留空保不变语义）。
func (f *Flow) Refresh(ctx context.Context, store *Store, instance string) error {
	row, err := store.Get(ctx, instance)
	if err != nil {
		return err
	}
	if row.Type != OAuth2TypeName {
		return ekiterrors.Newf("实例 %s 非 %s 类型", instance, OAuth2TypeName)
	}
	fields, err := store.DecryptFields(ctx, row)
	if err != nil {
		return err
	}
	if strings.TrimSpace(fields["refresh_token"]) == "" {
		return ekiterrors.Newf("实例 %s 无 refresh_token（IdP 未下发或历史授权），请重新授权", instance)
	}
	updated, err := f.exchange(ctx, store, instance, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {fields["refresh_token"]},
	})
	if err != nil {
		return err
	}
	if _, err := store.Update(ctx, instance, updated, nil); err != nil {
		return ekiterrors.Wrap(err, "token 回写失败")
	}
	return nil
}

// RefreshDue 实例是否临近过期（sweep 判据：expires_atRFC3339 落在 grace 窗内或已过期）。
func RefreshDue(fields map[string]string, now time.Time) bool {
	exp, err := time.Parse(time.RFC3339, strings.TrimSpace(fields["expires_at"]))
	if err != nil {
		return false // 无/坏 expires_at：不进 sweep（无法判到期——重新授权时自然覆写）
	}
	return now.Add(oauthGrace).After(exp)
}

// exchange token 端点调用 + 实例字段回写集拼装（access_token 必有；refresh_token/
// expires_in 有则带）。client 凭据从实例字段解密读取（不落内存外任何处）。
func (f *Flow) exchange(ctx context.Context, store *Store, instance string, form url.Values) (map[string]string, error) {
	row, err := store.Get(ctx, instance)
	if err != nil {
		return nil, err
	}
	fields, err := store.DecryptFields(ctx, row)
	if err != nil {
		return nil, err
	}
	tokenURL := strings.TrimSpace(fields["token_url"])
	clientID := strings.TrimSpace(fields["client_id"])
	clientSecret := fields["client_secret"]
	if tokenURL == "" || clientID == "" || clientSecret == "" {
		return nil, ekiterrors.Newf("实例 %s 缺 token_url/client_id/client_secret 字段", instance)
	}
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := f.http.Do(req)
	if err != nil {
		return nil, ekiterrors.Wrap(err, "token 端点不可达")
	}
	defer resp.Body.Close()
	var body struct {
		AccessToken string `json:"access_token"`
		RefreshTok  string `json:"refresh_token"`
		ExpiresIn   int64  `json:"expires_in"`
		Error       string `json:"error"`
		ErrorDesc   string `json:"error_description"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, ekiterrors.Newf("token 端点响应非 JSON（status=%d）", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK || body.AccessToken == "" {
		desc := body.ErrorDesc
		if desc == "" {
			desc = body.Error
		}
		return nil, ekiterrors.Newf("token 交换被拒（status=%d）: %s", resp.StatusCode, desc)
	}
	out := map[string]string{"access_token": body.AccessToken}
	if body.RefreshTok != "" {
		out["refresh_token"] = body.RefreshTok
	}
	if body.ExpiresIn > 0 {
		out["expires_at"] = time.Now().Add(time.Duration(body.ExpiresIn) * time.Second).UTC().Format(time.RFC3339)
	}
	return out, nil
}

func (f *Flow) gcLocked() {
	now := f.now()
	for k, p := range f.pending {
		if now.After(p.expiry) {
			delete(f.pending, k)
			if f.byInst[p.instance] == k {
				delete(f.byInst, p.instance)
			}
		}
	}
}
