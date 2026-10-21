package fakeoidc

// fakeoidc_test.go — 假 OIDC IdP 夹具（internal/e2etool/fakeoidc）的行为钉子。
//
// 背景：夹具语义是「已知的、被文档化的松语义」（AGENTS.md 记有在案的
// 「绑定失败被吞 → 空错误串假红」）。本文件的职责不是修语义，而是把当前语义钉死，
// 使将来的改动必须显式：
//   - authorize 六项形参缺一即错一律 400；
//   - 授权码一次性核销，且核销发生在 PKCE 对账之前（对账失败同样作废授权码）；
//   - PKCE S256 严格对账（用 RFC 7636 官方向量钉死 challenge 算法）；
//   - id_token RS256 + kid=k1，JWKS 发布的 n/e 真能验签（并能拒绝别的公钥）；
//   - login_hint 即签发身份（体现在 preferred_username/sub）。
//
// 只加测试，不改生产代码。

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v4"
)

// 全包共用一把现场生成的 RSA 私钥：keygen 较慢，-count=3 复用同一把避免重复开销。
var (
	testKeyOnce sync.Once
	testKey     *rsa.PrivateKey
	testKeyErr  error
)

func sharedKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	testKeyOnce.Do(func() { testKey, testKeyErr = rsa.GenerateKey(rand.Reader, 2048) })
	if testKeyErr != nil {
		t.Fatalf("rsa keygen 失败: %v", testKeyErr)
	}
	return testKey
}

// newTestIDP 直接构造未导出的 idp 结构体（内部测试包特权）。
func newTestIDP(t *testing.T) *idp {
	t.Helper()
	return &idp{
		addr:      "127.0.0.1:18946",
		clientID:  "bianque",
		username:  "sso-user",
		key:       sharedKey(t),
		authCodes: map[string]authCode{},
	}
}

// authParamsForVerifier 合出与给定 verifier 配对的合法 authorize 形参。
func authParamsForVerifier(verifier string) url.Values {
	q := authParams()
	q.Set("code_challenge", oidcS256(verifier))
	return q
}

// jwksDoc 是 JWKS 响应的最小解析形态（与生产代码的输出字段对齐）。
type jwksDoc struct {
	Keys []struct {
		Kty string `json:"kty"`
		Kid string `json:"kid"`
		N   string `json:"n"`
		E   string `json:"e"`
	} `json:"keys"`
}

// call 直接调未导出的 handler（不走网络），把响应录到 recorder。
func call(t *testing.T, h http.HandlerFunc, method, target, contentType, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, rdr)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

// callForm 以 x-www-form-urlencoded 提交表单。
func callForm(t *testing.T, h http.HandlerFunc, method, target string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	return call(t, h, method, target, "application/x-www-form-urlencoded", form.Encode())
}

// authorizeFor 走一次 authorize 并回传授权码（夹具的 code 形态由生产代码生成）。
func authorizeFor(t *testing.T, p *idp, q url.Values) string {
	t.Helper()
	rec := call(t, p.authorize, http.MethodGet, "/authorize?"+q.Encode(), "", "")
	if rec.Code != http.StatusFound {
		t.Fatalf("authorize 应 302: got %d body=%s", rec.Code, rec.Body.String())
	}
	loc := rec.Header().Get("Location")
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatalf("Location 不可解析: %v (%q)", err, loc)
	}
	code := u.Query().Get("code")
	if code == "" {
		t.Fatalf("Location 缺 code: %q", loc)
	}
	return code
}

// authParams 合出一组合法的 authorize 形参（用例按需覆盖个别项）。
func authParams() url.Values {
	return url.Values{
		"response_type":         {"code"},
		"client_id":             {"bianque"},
		"redirect_uri":          {"http://app.example/cb"},
		"state":                 {"st-1"},
		"nonce":                 {"nonce-1"},
		"code_challenge":        {"E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"},
		"code_challenge_method": {"S256"},
	}
}

// jwksPublicKey 从 JWKS 文档还原 RSA 公钥（顺带钉住 kty/kid/base64url 无 padding）。
func jwksPublicKey(t *testing.T, doc jwksDoc) *rsa.PublicKey {
	t.Helper()
	if len(doc.Keys) != 1 {
		t.Fatalf("JWKS 应恰好 1 把钥匙: got %d", len(doc.Keys))
	}
	k := doc.Keys[0]
	if k.Kty != "RSA" {
		t.Fatalf("kty 应为 RSA: %q", k.Kty)
	}
	if k.Kid != "k1" {
		t.Fatalf("kid 应为 k1: %q", k.Kid)
	}
	if strings.Contains(k.N, "=") || strings.Contains(k.E, "=") {
		t.Fatalf("n/e 须 base64url 无 padding: n=%q e=%q", k.N, k.E)
	}
	nBytes, err := base64.RawURLEncoding.DecodeString(k.N)
	if err != nil {
		t.Fatalf("n 解码失败: %v", err)
	}
	eBytes, err := base64.RawURLEncoding.DecodeString(k.E)
	if err != nil {
		t.Fatalf("e 解码失败: %v", err)
	}
	pub := &rsa.PublicKey{N: new(big.Int).SetBytes(nBytes)}
	for _, b := range eBytes {
		pub.E = pub.E<<8 | int(b)
	}
	if pub.E == 0 {
		t.Fatal("e 解出 0")
	}
	return pub
}

// verifyIDToken 用给定公钥验签并回传 claims（强制 RS256）。
func verifyIDToken(t *testing.T, raw string, pub *rsa.PublicKey) jwt.MapClaims {
	t.Helper()
	tok, err := jwt.NewParser(jwt.WithValidMethods([]string{"RS256"})).Parse(raw, func(*jwt.Token) (any, error) {
		return pub, nil
	})
	if err != nil {
		t.Fatalf("id_token 验签失败: %v", err)
	}
	if !tok.Valid {
		t.Fatal("id_token 标记为无效")
	}
	if alg, _ := tok.Header["alg"].(string); alg != "RS256" {
		t.Fatalf("alg 应为 RS256: %q", alg)
	}
	if kid, _ := tok.Header["kid"].(string); kid != "k1" {
		t.Fatalf("kid 应为 k1: %q", kid)
	}
	claims, ok := tok.Claims.(jwt.MapClaims)
	if !ok {
		t.Fatalf("claims 形态错: %T", tok.Claims)
	}
	return claims
}

// TestOidcS256MatchesRFC7636Vector 用 RFC 7636 附录 B 官方向量钉死 challenge 算法。
func TestOidcS256MatchesRFC7636Vector(t *testing.T) {
	const verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	const want = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	got := oidcS256(verifier)
	if got != want {
		t.Fatalf("S256 challenge 错: got %q want %q", got, want)
	}
	if strings.ContainsAny(got, "=+/") {
		t.Fatalf("challenge 须 base64url 无 padding: %q", got)
	}
	if len(got) != 43 {
		t.Fatalf("SHA-256 的 base64url 长度应 43: got %d (%q)", len(got), got)
	}
}

// TestIssuerIsHTTPPrefixedAddr 钉死 issuer 形态（http:// + addr，无尾斜杠）。
func TestIssuerIsHTTPPrefixedAddr(t *testing.T) {
	p := newTestIDP(t)
	if got, want := p.iss(), "http://127.0.0.1:18946"; got != want {
		t.Fatalf("iss() 错: got %q want %q", got, want)
	}
}

// TestDiscoveryDocument 钉死发现文档四字段与「端点以 issuer 为前缀」。
func TestDiscoveryDocument(t *testing.T) {
	p := newTestIDP(t)
	rec := call(t, p.discovery, http.MethodGet, "/.well-known/openid-configuration", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("discovery 状态码应 200: got %d", rec.Code)
	}
	var doc map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("discovery 响应非 JSON: %v (%s)", err, rec.Body.String())
	}
	iss := p.iss()
	if doc["issuer"] != iss {
		t.Fatalf("issuer 错: got %q want %q", doc["issuer"], iss)
	}
	for field, want := range map[string]string{
		"authorization_endpoint": iss + "/authorize",
		"token_endpoint":         iss + "/token",
		"jwks_uri":               iss + "/jwks.json",
	} {
		if doc[field] != want {
			t.Fatalf("%s 错: got %q want %q", field, doc[field], want)
		}
		if !strings.HasPrefix(doc[field], iss) {
			t.Fatalf("%s 未以 issuer 为前缀: %q", field, doc[field])
		}
	}
}

// TestJWKSPublishesUsableRSAKey 钉死 JWKS 的 kty/kid 与 base64url 无 padding 的 n/e。
func TestJWKSPublishesUsableRSAKey(t *testing.T) {
	p := newTestIDP(t)
	rec := call(t, p.jwks, http.MethodGet, "/jwks.json", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("jwks 状态码应 200: got %d", rec.Code)
	}
	var doc jwksDoc
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("jwks 响应非 JSON: %v (%s)", err, rec.Body.String())
	}
	pub := jwksPublicKey(t, doc)
	if pub.N.Cmp(p.key.N) != 0 {
		t.Fatal("JWKS 的 n 与私钥模数不符")
	}
	if pub.E != p.key.E {
		t.Fatalf("JWKS 的 e 错: got %d want %d", pub.E, p.key.E)
	}
	if pub.N.Sign() <= 0 {
		t.Fatal("JWKS 的 n 非正")
	}
}

// TestAuthorizeRejectsBadParams 逐项钉死 authorize 的六项缺参/错参 → 400。
func TestAuthorizeRejectsBadParams(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(q url.Values)
	}{
		{"缺 response_type", func(q url.Values) { q.Del("response_type") }},
		{"response_type 非 code", func(q url.Values) { q.Set("response_type", "token") }},
		{"缺 client_id", func(q url.Values) { q.Del("client_id") }},
		{"client_id 与配置不符", func(q url.Values) { q.Set("client_id", "other-client") }},
		{"缺 redirect_uri", func(q url.Values) { q.Del("redirect_uri") }},
		{"redirect_uri 空串", func(q url.Values) { q.Set("redirect_uri", "") }},
		{"缺 state", func(q url.Values) { q.Del("state") }},
		{"state 空串", func(q url.Values) { q.Set("state", "") }},
		{"缺 code_challenge", func(q url.Values) { q.Del("code_challenge") }},
		{"code_challenge 空串", func(q url.Values) { q.Set("code_challenge", "") }},
		{"缺 code_challenge_method", func(q url.Values) { q.Del("code_challenge_method") }},
		{"code_challenge_method 非 S256", func(q url.Values) { q.Set("code_challenge_method", "plain") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newTestIDP(t)
			q := authParams()
			tc.mutate(q)
			rec := call(t, p.authorize, http.MethodGet, "/authorize?"+q.Encode(), "", "")
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("状态码应 400: got %d body=%s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), "authorize 参数缺项") {
				t.Fatalf("错误文案错: %q", rec.Body.String())
			}
			if len(p.authCodes) != 0 {
				t.Fatalf("拒绝路径不应签发授权码: %+v", p.authCodes)
			}
		})
	}
}

// TestAuthorizeSuccessRedirectsWithCodeAndState 钉死成功路径：302 + Location 形态 + 授权码落库内容。
func TestAuthorizeSuccessRedirectsWithCodeAndState(t *testing.T) {
	p := newTestIDP(t)
	q := authParams()
	q.Set("login_hint", "")
	rec := call(t, p.authorize, http.MethodGet, "/authorize?"+q.Encode(), "", "")
	if rec.Code != http.StatusFound {
		t.Fatalf("authorize 应 302: got %d body=%s", rec.Code, rec.Body.String())
	}
	loc := rec.Header().Get("Location")
	if !strings.HasPrefix(loc, "http://app.example/cb?code=code-") {
		t.Fatalf("Location 形态错: %q", loc)
	}
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatalf("Location 不可解析: %v (%q)", err, loc)
	}
	if got := u.Query().Get("state"); got != "st-1" {
		t.Fatalf("state 未原样回显: got %q", got)
	}
	code := u.Query().Get("code")
	if !strings.HasPrefix(code, "code-") {
		t.Fatalf("code 形态错: %q", code)
	}
	p.mu.Lock()
	entry, ok := p.authCodes[code]
	p.mu.Unlock()
	if !ok {
		t.Fatalf("授权码未落库: %q", code)
	}
	if entry.challenge != q.Get("code_challenge") {
		t.Fatalf("challenge 落库错: %q", entry.challenge)
	}
	if entry.nonce != "nonce-1" {
		t.Fatalf("nonce 落库错: %q", entry.nonce)
	}
	if entry.username != "sso-user" {
		t.Fatalf("无 login_hint 时身份应回落 --username: got %q", entry.username)
	}
}

// TestAuthorizeEchoesStateVerbatim 钉死 state 的原样回显（夹具不转义，与 fakeidp 形态不同）。
func TestAuthorizeEchoesStateVerbatim(t *testing.T) {
	p := newTestIDP(t)
	q := authParams()
	q.Set("state", "a&b=c")
	rec := call(t, p.authorize, http.MethodGet, "/authorize?"+q.Encode(), "", "")
	if rec.Code != http.StatusFound {
		t.Fatalf("authorize 应 302: got %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.HasSuffix(loc, "&state=a&b=c") {
		t.Fatalf("state 应原样回显: %q", loc)
	}
}

// TestTokenRejectsUnknownCode 钉死未知授权码 → 400。
func TestTokenRejectsUnknownCode(t *testing.T) {
	p := newTestIDP(t)
	rec := callForm(t, p.token, http.MethodPost, "/token", url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {"code-never-issued"},
		"code_verifier": {"whatever"},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("未知 code 应 400: got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "bad code or verifier") {
		t.Fatalf("错误文案错: %q", rec.Body.String())
	}
}

// TestTokenRejectsMalformedForm 钉死表单解析失败 → 400（不是落到核销分支）。
func TestTokenRejectsMalformedForm(t *testing.T) {
	p := newTestIDP(t)
	rec := call(t, p.token, http.MethodPost, "/token", "application/x-www-form-urlencoded", "code=%zz")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("坏表单应 400: got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "form") {
		t.Fatalf("错误文案错: %q", rec.Body.String())
	}
}

// TestTokenAuthorisationCodeIsSingleUse 钉死授权码一次性核销。
func TestTokenAuthorisationCodeIsSingleUse(t *testing.T) {
	p := newTestIDP(t)
	verifier := "verifier-single-use-0123456789012345678"
	code := authorizeFor(t, p, authParamsForVerifier(verifier))
	form := url.Values{"code": {code}, "code_verifier": {verifier}}

	rec := callForm(t, p.token, http.MethodPost, "/token", form)
	if rec.Code != http.StatusOK {
		t.Fatalf("首次核销应 200: got %d body=%s", rec.Code, rec.Body.String())
	}
	rec2 := callForm(t, p.token, http.MethodPost, "/token", form)
	if rec2.Code != http.StatusBadRequest {
		t.Fatalf("授权码二次使用应 400: got %d body=%s", rec2.Code, rec2.Body.String())
	}
	if !strings.Contains(rec2.Body.String(), "bad code or verifier") {
		t.Fatalf("错误文案错: %q", rec2.Body.String())
	}
}

// TestTokenWrongVerifierRejectedAndBurnsCode 钉死 PKCE 严格对账，
// 并钉住「核销先于对账」的语义：对账失败同样作废授权码。
func TestTokenWrongVerifierRejectedAndBurnsCode(t *testing.T) {
	p := newTestIDP(t)
	verifier := "verifier-pkce-strict-0123456789012345678"
	code := authorizeFor(t, p, authParamsForVerifier(verifier))

	bad := callForm(t, p.token, http.MethodPost, "/token", url.Values{
		"code": {code}, "code_verifier": {"wrong-verifier"},
	})
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("verifier 不匹配应 400: got %d body=%s", bad.Code, bad.Body.String())
	}
	if !strings.Contains(bad.Body.String(), "bad code or verifier") {
		t.Fatalf("错误文案错: %q", bad.Body.String())
	}

	good := callForm(t, p.token, http.MethodPost, "/token", url.Values{
		"code": {code}, "code_verifier": {verifier},
	})
	if good.Code != http.StatusBadRequest {
		t.Fatalf("对账失败后授权码应已作废: got %d body=%s", good.Code, good.Body.String())
	}
}

// TestTokenReturnsBearerTokens 钉死 token 成功响应的三字段。
func TestTokenReturnsBearerTokens(t *testing.T) {
	p := newTestIDP(t)
	verifier := "verifier-bearer-012345678901234567890"
	code := authorizeFor(t, p, authParamsForVerifier(verifier))
	rec := callForm(t, p.token, http.MethodPost, "/token", url.Values{
		"code": {code}, "code_verifier": {verifier},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("token 应 200: got %d body=%s", rec.Code, rec.Body.String())
	}
	var out map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("token 响应非 JSON: %v (%s)", err, rec.Body.String())
	}
	if out["access_token"] != "fake-at" {
		t.Fatalf("access_token 错: %q", out["access_token"])
	}
	if out["token_type"] != "Bearer" {
		t.Fatalf("token_type 错: %q", out["token_type"])
	}
	if out["id_token"] == "" {
		t.Fatal("id_token 缺失")
	}
}

// TestTokenSigningFailureReturns500 钉死 id_token 签发失败 → 500（不发半成品令牌）。
func TestTokenSigningFailureReturns500(t *testing.T) {
	p := newTestIDP(t)
	// 退化私钥：模数合法但缺私钥指数 ⇒ crypto/rsa 拒签（"missing private exponent"），
	// SignedString 返回错误 ⇒ 夹具落 500 而不是发一个坏令牌。
	p.key = &rsa.PrivateKey{PublicKey: sharedKey(t).PublicKey}
	verifier := "verifier-sign-fail-01234567890123456789"
	code := authorizeFor(t, p, authParamsForVerifier(verifier))
	rec := callForm(t, p.token, http.MethodPost, "/token", url.Values{
		"code": {code}, "code_verifier": {verifier},
	})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("签名失败应 500: got %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "sign") {
		t.Fatalf("错误文案错: %q", rec.Body.String())
	}
}

// TestIDTokenClaimsAndSignature 端到端钉死 id_token：RS256 签名真能验签（且换公钥即拒），
// claims 齐备（iss/aud/sub/preferred_username/nonce/exp/iat）。
func TestIDTokenClaimsAndSignature(t *testing.T) {
	p := newTestIDP(t)
	verifier := "verifier-claims-0123456789012345678901234"
	challenge := oidcS256(verifier)
	q := authParams()
	q.Set("code_challenge", challenge)
	q.Set("nonce", "nonce-claims")

	jwksRec := call(t, p.jwks, http.MethodGet, "/jwks.json", "", "")
	var jwks jwksDoc
	if err := json.Unmarshal(jwksRec.Body.Bytes(), &jwks); err != nil {
		t.Fatalf("jwks 响应非 JSON: %v", err)
	}
	pub := jwksPublicKey(t, jwks)

	code := authorizeFor(t, p, q)
	rec := callForm(t, p.token, http.MethodPost, "/token", url.Values{
		"code": {code}, "code_verifier": {verifier},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("token 应 200: got %d body=%s", rec.Code, rec.Body.String())
	}
	var out map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("token 响应非 JSON: %v", err)
	}
	claims := verifyIDToken(t, out["id_token"], pub)

	if claims["iss"] != p.iss() {
		t.Fatalf("iss 错: got %v want %v", claims["iss"], p.iss())
	}
	if claims["aud"] != p.clientID {
		t.Fatalf("aud 错: got %v want %v", claims["aud"], p.clientID)
	}
	if claims["sub"] != "sub-sso-user" {
		t.Fatalf("sub 错: got %v", claims["sub"])
	}
	if claims["preferred_username"] != "sso-user" {
		t.Fatalf("preferred_username 错: got %v", claims["preferred_username"])
	}
	if claims["nonce"] != "nonce-claims" {
		t.Fatalf("nonce 错: got %v", claims["nonce"])
	}
	exp, _ := claims["exp"].(float64)
	iat, _ := claims["iat"].(float64)
	if int64(exp-iat) != 3600 {
		t.Fatalf("exp-iat 应 3600: got %v", exp-iat)
	}
	if delta := int64(exp) - time.Now().Unix(); delta < 3500 || delta > 3700 {
		t.Fatalf("exp 应约一小时后: got %v (now=%d)", delta, time.Now().Unix())
	}
	if int64(iat) > time.Now().Unix()+5 || int64(iat) < time.Now().Unix()-5 {
		t.Fatalf("iat 应约当前: got %v", claims["iat"])
	}

	// 换一把公钥必须验不过——否则上面的「验签通过」不说明签名真被校验。
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa keygen 失败: %v", err)
	}
	if _, err := jwt.NewParser(jwt.WithValidMethods([]string{"RS256"})).Parse(out["id_token"], func(*jwt.Token) (any, error) {
		return &other.PublicKey, nil
	}); err == nil {
		t.Fatal("换公钥应验签失败（说明签名未被真校验）")
	}
}

// TestLoginHintSelectsIssuedIdentity 端到端钉死 login_hint 即签发身份（体现在 claims 上）。
func TestLoginHintSelectsIssuedIdentity(t *testing.T) {
	cases := []struct {
		name         string
		loginHint    string
		wantUsername string
	}{
		{"给 login_hint 用它当身份", "alice@corp", "alice@corp"},
		{"不给 login_hint 用 --username 缺省身份", "", "sso-user"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newTestIDP(t)
			verifier := "verifier-hint-01234567890123456789012345"
			q := authParams()
			q.Set("code_challenge", oidcS256(verifier))
			if tc.loginHint != "" {
				q.Set("login_hint", tc.loginHint)
			}
			code := authorizeFor(t, p, q)
			rec := callForm(t, p.token, http.MethodPost, "/token", url.Values{
				"code": {code}, "code_verifier": {verifier},
			})
			if rec.Code != http.StatusOK {
				t.Fatalf("token 应 200: got %d body=%s", rec.Code, rec.Body.String())
			}
			var out map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Fatalf("token 响应非 JSON: %v", err)
			}
			claims := verifyIDToken(t, out["id_token"], &p.key.PublicKey)
			if claims["preferred_username"] != tc.wantUsername {
				t.Fatalf("preferred_username 错: got %v want %v", claims["preferred_username"], tc.wantUsername)
			}
			if claims["sub"] != "sub-"+tc.wantUsername {
				t.Fatalf("sub 应跟随身份: got %v want %v", claims["sub"], "sub-"+tc.wantUsername)
			}
		})
	}
}

// --- 以下是 CLI 入口（Main）层面的钉子 ---

// plainClient 直连本地夹具（禁用环境代理，避免 HTTP_PROXY 干扰回环请求）。
var plainClient = &http.Client{
	Timeout:   10 * time.Second,
	Transport: &http.Transport{Proxy: nil},
}

// noRedirectClient 用于 authorize——夹具 302 到不可达地址，必须不跟随。
var noRedirectClient = &http.Client{
	Timeout:   10 * time.Second,
	Transport: &http.Transport{Proxy: nil},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// freeAddr 探一个空闲回环端口（不写死端口——避免与并行会话的 e2e 互踩）。
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("探空闲端口失败: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("释放空闲端口失败: %v", err)
	}
	return addr
}

// TestMainServesFullOIDCFlow 覆盖 Main 的真实服务形态：discovery→jwks→authorize→token→验签全链。
func TestMainServesFullOIDCFlow(t *testing.T) {
	addr := freeAddr(t)
	const clientID = "bianque-e2e"
	const username = "sso-main"
	base := "http://" + addr

	// Main 用 flag 解析且 ListenAndServe 阻塞 ⇒ 放 goroutine 里跑，轮询就绪。
	go func() { _ = Main([]string{"--addr", addr, "--client-id", clientID, "--username", username}) }()
	waitReady(t, base+"/.well-known/openid-configuration")

	// discovery：端点以 issuer 为前缀
	resp, err := plainClient.Get(base + "/.well-known/openid-configuration")
	if err != nil {
		t.Fatalf("拉 discovery 失败: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("discovery 状态码应 200: got %d", resp.StatusCode)
	}
	var doc map[string]string
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("discovery 响应非 JSON: %v", err)
	}
	if doc["issuer"] != base {
		t.Fatalf("issuer 错: got %q want %q", doc["issuer"], base)
	}
	for field, want := range map[string]string{
		"authorization_endpoint": base + "/authorize",
		"token_endpoint":         base + "/token",
		"jwks_uri":               base + "/jwks.json",
	} {
		if doc[field] != want {
			t.Fatalf("%s 错: got %q want %q", field, doc[field], want)
		}
	}

	// jwks → 公钥
	jwksResp, err := plainClient.Get(base + "/jwks.json")
	if err != nil {
		t.Fatalf("拉 jwks 失败: %v", err)
	}
	jwksBody, _ := io.ReadAll(jwksResp.Body)
	_ = jwksResp.Body.Close()
	var jwks jwksDoc
	if err := json.Unmarshal(jwksBody, &jwks); err != nil {
		t.Fatalf("jwks 响应非 JSON: %v", err)
	}
	pub := jwksPublicKey(t, jwks)

	// authorize（用 --client-id 传入的 client_id ⇒ 证明 flag 生效）
	verifier := "verifier-main-flow-012345678901234567890"
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {"http://app.example/cb"},
		"state":                 {"st-main"},
		"nonce":                 {"nonce-main"},
		"code_challenge":        {oidcS256(verifier)},
		"code_challenge_method": {"S256"},
	}
	authResp, err := noRedirectClient.Get(base + "/authorize?" + q.Encode())
	if err != nil {
		t.Fatalf("拉 authorize 失败: %v", err)
	}
	_ = authResp.Body.Close()
	if authResp.StatusCode != http.StatusFound {
		t.Fatalf("authorize 应 302: got %d", authResp.StatusCode)
	}
	loc := authResp.Header.Get("Location")
	locURL, err := url.Parse(loc)
	if err != nil {
		t.Fatalf("Location 不可解析: %v (%q)", err, loc)
	}
	code := locURL.Query().Get("code")
	if code == "" {
		t.Fatalf("Location 缺 code: %q", loc)
	}
	if locURL.Query().Get("state") != "st-main" {
		t.Fatalf("state 未回显: %q", loc)
	}

	// token → id_token 验签 + claims
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"code_verifier": {verifier},
	}
	tokResp, err := plainClient.PostForm(base+"/token", form)
	if err != nil {
		t.Fatalf("token 请求失败: %v", err)
	}
	tokBody, _ := io.ReadAll(tokResp.Body)
	_ = tokResp.Body.Close()
	if tokResp.StatusCode != http.StatusOK {
		t.Fatalf("token 应 200: got %d body=%s", tokResp.StatusCode, tokBody)
	}
	var out map[string]string
	if err := json.Unmarshal(tokBody, &out); err != nil {
		t.Fatalf("token 响应非 JSON: %v", err)
	}
	claims := verifyIDToken(t, out["id_token"], pub)
	if claims["iss"] != base {
		t.Fatalf("iss 错: got %v want %v", claims["iss"], base)
	}
	if claims["aud"] != clientID {
		t.Fatalf("aud 应等于 --client-id: got %v want %v", claims["aud"], clientID)
	}
	if claims["preferred_username"] != username {
		t.Fatalf("preferred_username 应等于 --username: got %v want %v", claims["preferred_username"], username)
	}
	if claims["sub"] != "sub-"+username {
		t.Fatalf("sub 错: got %v", claims["sub"])
	}
	if claims["nonce"] != "nonce-main" {
		t.Fatalf("nonce 错: got %v", claims["nonce"])
	}
	if out["access_token"] != "fake-at" || out["token_type"] != "Bearer" {
		t.Fatalf("token 响应字段错: %+v", out)
	}
}

// TestMainReturnsExitCodeWhenAddressTaken 钉死监听失败时 Main 的退出码 1。
func TestMainReturnsExitCodeWhenAddressTaken(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("占位监听失败: %v", err)
	}
	defer func() { _ = ln.Close() }()
	addr := ln.Addr().String()
	if code := Main([]string{"--addr", addr}); code != 1 {
		t.Fatalf("监听失败时 Main 应返回 1: got %d", code)
	}
}

// waitReady 轮询端点直到服务就绪（Main 阻塞在 ListenAndServe，只能轮询）。
func waitReady(t *testing.T, endpoint string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := plainClient.Get(endpoint)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("夹具未在超时内就绪: %s", endpoint)
}
