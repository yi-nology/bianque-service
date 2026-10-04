package auth

// OIDC 客户端单测（批次九十二）：httptest 内嵌假 IdP（发现文档/JWKS/token 三端点 +
// RSA 现场签发），走通 BeginLogin→authorize→CompleteLogin 全链；负例覆盖坏 state/
// aud 不匹配/未配置。

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v4"
)

type fakeIdP struct {
	srv   *httptest.Server
	key   *rsa.PrivateKey
	iss   string
	aud   string
	mu    sync.Mutex
	codes map[string]oidcCode // code → challenge+nonce（一次性）
}

type oidcCode struct {
	challenge string
	nonce     string
}

func newFakeIdP(t *testing.T, aud string) *fakeIdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &fakeIdP{key: key, aud: aud, codes: map[string]oidcCode{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer":                 p.iss,
			"authorization_endpoint": p.iss + "/authorize",
			"token_endpoint":         p.iss + "/token",
			"jwks_uri":               p.iss + "/jwks.json",
		})
	})
	mux.HandleFunc("/jwks.json", func(w http.ResponseWriter, _ *http.Request) {
		b := key.PublicKey.N.Bytes()
		e := []byte{byte(key.PublicKey.E >> 16), byte(key.PublicKey.E >> 8), byte(key.PublicKey.E)}
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "kid": "k1",
			"n": base64.RawURLEncoding.EncodeToString(b),
			"e": base64.RawURLEncoding.EncodeToString(e),
		}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		p.mu.Lock()
		code, ok := p.codes[r.Form.Get("code")]
		delete(p.codes, r.Form.Get("code")) // 一次性
		p.mu.Unlock()
		if !ok || oidcS256(r.Form.Get("code_verifier")) != code.challenge {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("bad code or verifier"))
			return
		}
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
			"iss": p.iss, "aud": p.aud, "sub": "sub-abc",
			"preferred_username": "sso-user", "nonce": code.nonce,
			"exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(),
		})
		tok.Header["kid"] = "k1"
		signed, _ := tok.SignedString(key)
		_ = json.NewEncoder(w).Encode(map[string]string{"id_token": signed, "access_token": "at"})
	})
	p.srv = httptest.NewServer(mux)
	p.iss = p.srv.URL
	return p
}

// issueCode 直接签发授权码（单元层绕过 /authorize 端点——IdP 自身语义不在受测面）。
func (p *fakeIdP) issueCode(challenge, nonce string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	code := fmt.Sprintf("code-%d", time.Now().UnixNano())
	p.codes[code] = oidcCode{challenge: challenge, nonce: nonce}
	return code
}

func oidcS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// flowOf 从客户端流转态取回 state 对应条目（PKCE verifier/nonce 只在服务端，测试对账用）。
func flowOf(c *OidcClient, state string) oidcFlow {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.flows[state]
}

func TestOidcClientRoundtrip(t *testing.T) {
	p := newFakeIdP(t, "bianque")
	defer p.srv.Close()
	c := NewOidcClient(OidcConfig{Issuer: p.iss, ClientID: "bianque", ClientSecret: "sec"})
	if !c.Enabled() {
		t.Fatal("三要素齐应启用")
	}
	const redirect = "http://app.example/api/v1/auth/oidc/callback"
	loc, err := c.BeginLogin(context.Background(), redirect, "client-uuid-1")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(loc)
	if err != nil || u.Scheme+"://"+u.Host+u.Path != p.iss+"/authorize" {
		t.Fatalf("授权端点形态错: %s", loc)
	}
	q := u.Query()
	if q.Get("response_type") != "code" || q.Get("client_id") != "bianque" ||
		q.Get("redirect_uri") != redirect || q.Get("code_challenge_method") != "S256" ||
		q.Get("code_challenge") == "" || q.Get("state") == "" || q.Get("nonce") == "" {
		t.Fatalf("授权参数缺项: %s", q)
	}
	flow := flowOf(c, q.Get("state"))
	if flow.Verifier == "" || flow.Nonce != q.Get("nonce") || flow.ClientID != "client-uuid-1" {
		t.Fatalf("流转态缺失: %+v", flow)
	}
	code := p.issueCode(oidcS256(flow.Verifier), flow.Nonce)
	sub, username, clientID, _, err := c.CompleteLogin(context.Background(), code, q.Get("state"), redirect)
	if err != nil {
		t.Fatal(err)
	}
	if sub != "sub-abc" || username != "sso-user" || clientID != "client-uuid-1" {
		t.Fatalf("claims 提取错: %s/%s/%s", sub, username, clientID)
	}
	// state 单次消费：重放即拒
	if _, _, _, _, err := c.CompleteLogin(context.Background(), code, q.Get("state"), redirect); err == nil {
		t.Fatal("state 重放应拒")
	}
}

func TestOidcClientNegatives(t *testing.T) {
	p := newFakeIdP(t, "bianque")
	defer p.srv.Close()
	// 坏 state
	c := NewOidcClient(OidcConfig{Issuer: p.iss, ClientID: "bianque", ClientSecret: "sec"})
	if _, _, _, _, err := c.CompleteLogin(context.Background(), "code", "forged-state", "http://x/cb"); err == nil {
		t.Fatal("坏 state 应拒")
	}
	// aud 不匹配：客户端配置的 client_id 与 IdP 签发 aud 不符
	c2 := NewOidcClient(OidcConfig{Issuer: p.iss, ClientID: "other-client", ClientSecret: "sec"})
	loc, err := c2.BeginLogin(context.Background(), "http://x/cb", "")
	if err != nil {
		t.Fatal(err)
	}
	q := func() url.Values {
		u, perr := url.Parse(loc)
		if perr != nil {
			t.Fatal(perr)
		}
		return u.Query()
	}()
	flow := flowOf(c2, q.Get("state"))
	code := p.issueCode(oidcS256(flow.Verifier), flow.Nonce)
	_, _, _, _, err = c2.CompleteLogin(context.Background(), code, q.Get("state"), "http://x/cb")
	if err == nil || !strings.Contains(err.Error(), "aud") {
		t.Fatalf("aud 不匹配应拒: %v", err)
	}
	// 未配置（三要素缺一）
	if _, err := NewOidcClient(OidcConfig{}).BeginLogin(context.Background(), "", ""); err == nil {
		t.Fatal("未配置应拒")
	}
}
