// Package fakeoidc 是 e2e 假 OIDC IdP 的可导入实现（批次九十二）：
// 最小 authorization code + PKCE S256 供应者，供 A88 沙盘全链验证
// （发现文档/authorize/token/jwks 四端点）。RSA 密钥现场生成、授权码一次性、
// PKCE 严格对账。仅测试用途——非生产 IdP（无 TLS/无用户交互页/无刷新）。
//
// 入口形态（批次三百五十六 cmd 入口收拢）：实现下沉为可导入包，Main(args) 返回
// 退出码；命令行面由 internal/e2etool 族门面分发（bianque e2e fakeoidc …）。
package fakeoidc

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v4"
)

type authCode struct {
	challenge string
	nonce     string
	username  string
}

type idp struct {
	addr      string
	clientID  string
	username  string
	key       *rsa.PrivateKey
	mu        sync.Mutex
	authCodes map[string]authCode
}

// Main 是命令行入口：起 IdP 服务并阻塞，返回进程退出码。
func Main(args []string) int {
	fs := flag.NewFlagSet("fakeoidc", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:18946", "监听地址")
	clientID := fs.String("client-id", "bianque", "接受的 client_id")
	username := fs.String("username", "sso-user", "签发 id_token 的 preferred_username")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		log.Printf("rsa keygen: %v", err)
		return 1
	}
	p := &idp{addr: *addr, clientID: *clientID, username: *username, key: key, authCodes: map[string]authCode{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", p.discovery)
	mux.HandleFunc("/jwks.json", p.jwks)
	mux.HandleFunc("/authorize", p.authorize)
	mux.HandleFunc("/token", p.token)
	log.Printf("fakeoidc listening on %s (client_id=%s username=%s)", *addr, *clientID, *username)
	if err := http.ListenAndServe(*addr, mux); err != nil {
		log.Printf("fakeoidc serve: %v", err)
		return 1
	}
	return 0
}

func (p *idp) iss() string { return "http://" + p.addr }

func (p *idp) discovery(w http.ResponseWriter, _ *http.Request) {
	_ = json.NewEncoder(w).Encode(map[string]string{
		"issuer":                 p.iss(),
		"authorization_endpoint": p.iss() + "/authorize",
		"token_endpoint":         p.iss() + "/token",
		"jwks_uri":               p.iss() + "/jwks.json",
	})
}

func (p *idp) jwks(w http.ResponseWriter, _ *http.Request) {
	b := p.key.N.Bytes()
	e := []byte{byte(p.key.E >> 16), byte(p.key.E >> 8), byte(p.key.E)}
	_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "kid": "k1",
		"n": base64.RawURLEncoding.EncodeToString(b),
		"e": base64.RawURLEncoding.EncodeToString(e),
	}}})
}

// authorize 校验客户端与 PKCE 形参 → 发一次性授权码 → 302 回 redirect_uri（无交互页，
// e2e 以 curl 直击；login_hint 即签发身份）。
func (p *idp) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("response_type") != "code" || q.Get("client_id") != p.clientID ||
		q.Get("redirect_uri") == "" || q.Get("state") == "" ||
		q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256" {
		http.Error(w, "authorize 参数缺项", http.StatusBadRequest)
		return
	}
	username := q.Get("login_hint")
	if username == "" {
		username = p.username
	}
	code := fmt.Sprintf("code-%d", time.Now().UnixNano())
	p.mu.Lock()
	p.authCodes[code] = authCode{challenge: q.Get("code_challenge"), nonce: q.Get("nonce"), username: username}
	p.mu.Unlock()
	http.Redirect(w, r, q.Get("redirect_uri")+"?code="+code+"&state="+q.Get("state"), http.StatusFound)
}

// token 一次性核销授权码 + PKCE S256 对账 → RS256 id_token（kid=k1）。
func (p *idp) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "form", http.StatusBadRequest)
		return
	}
	p.mu.Lock()
	entry, ok := p.authCodes[r.Form.Get("code")]
	delete(p.authCodes, r.Form.Get("code"))
	p.mu.Unlock()
	if !ok || oidcS256(r.Form.Get("code_verifier")) != entry.challenge {
		http.Error(w, "bad code or verifier", http.StatusBadRequest)
		return
	}
	now := time.Now()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": p.iss(), "aud": p.clientID, "sub": "sub-" + entry.username,
		"preferred_username": entry.username, "nonce": entry.nonce,
		"exp": now.Add(time.Hour).Unix(), "iat": now.Unix(),
	})
	tok.Header["kid"] = "k1"
	signed, err := tok.SignedString(p.key)
	if err != nil {
		http.Error(w, "sign", http.StatusInternalServerError)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"id_token": signed, "access_token": "fake-at", "token_type": "Bearer"})
}

func oidcS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
