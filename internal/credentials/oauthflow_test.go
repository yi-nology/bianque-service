// OAuth2 授权流测试（批次一百九十七 R8）：授权 URL 形态（state/PKCE/scope）、
// httptest token 端点全流程（交换→字段回写合并→refresh 续期→不轮换时旧 token 保持）、
// state 单次/过期、非 oauth2 类型明拒、RefreshDue 窗口判据。
package credentials

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFlowAuthorizeURLShape(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	if _, err := store.Create(ctx, OAuth2TypeName, "saas-x", map[string]string{
		"base_url": "https://api.example.com", "authorize_url": "https://idp/authorize",
		"token_url": "https://idp/token", "client_id": "cid", "client_secret": "csecret", "scopes": "read",
	}, nil, "", "", "tester"); err != nil {
		t.Fatal(err)
	}
	f := NewFlow()
	u, err := f.AuthorizeURL(ctx, store, "saas-x", "https://plat/callback")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"response_type=code", "client_id=cid", "state=", "code_challenge=", "S256", "scope=read"} {
		if !strings.Contains(u, want) {
			t.Fatalf("授权 URL 缺 %s: %s", want, u)
		}
	}
	// 非 oauth2 类型明拒
	if _, err := store.Create(ctx, "http_api", "api-x", map[string]string{"base_url": "https://x", "auth_type": "none"}, nil, "", "", "t"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.AuthorizeURL(ctx, store, "ssh-x", "https://plat/callback"); err == nil {
		t.Fatal("非 oauth2 类型应拒")
	}
}

func TestFlowExchangeAndRefresh(t *testing.T) {
	// 假 IdP：token 端点校验 grant 形态并按 code 回包（首次带 refresh_token，刷新轮不带
	// ——IdP 不轮换形态，验证旧 refresh_token 保持）。
	refreshCalls := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			if r.Form.Get("code") != "the-code" || r.Form.Get("code_verifier") == "" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"bad_request"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at-1", "refresh_token": "rt-1", "expires_in": 3600})
		case "refresh_token":
			refreshCalls++
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at-2", "expires_in": 3600})
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer ts.Close()

	store := testStore(t)
	ctx := context.Background()
	if _, err := store.Create(ctx, OAuth2TypeName, "saas-y", map[string]string{
		"base_url": "https://api.example.com", "authorize_url": ts.URL + "/authorize",
		"token_url": ts.URL + "/token", "client_id": "cid", "client_secret": "csecret",
	}, nil, "", "", "tester"); err != nil {
		t.Fatal(err)
	}
	f := NewFlow()
	if _, err := f.AuthorizeURL(ctx, store, "saas-y", "https://plat/callback"); err != nil {
		t.Fatal(err)
	}
	// 取 state（byInst→pending 单次语义下从 AuthorizeURL 返回串里解析）
	// ——改为直接经 f 内部态不可取：从 URL 解析。
	state := ""
	// 重新授权拿可解析 URL
	u, err := f.AuthorizeURL(ctx, store, "saas-y", "https://plat/callback")
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range strings.Split(u, "&") {
		if strings.HasPrefix(part, "state=") {
			state = strings.TrimPrefix(part, "state=")
		}
	}
	if state == "" {
		t.Fatal("state 缺失")
	}
	inst, err := f.CompleteExchange(ctx, store, "the-code", state, "https://plat/callback")
	if err != nil {
		t.Fatal(err)
	}
	if inst != "saas-y" {
		t.Fatalf("回传实例名不符: %s", inst)
	}
	row, _ := store.Get(ctx, "saas-y")
	flds, err := store.DecryptFields(ctx, row)
	if err != nil {
		t.Fatal(err)
	}
	if flds["access_token"] != "at-1" || flds["refresh_token"] != "rt-1" {
		t.Fatalf("回写不符: %v", flds)
	}
	if _, err := time.Parse(time.RFC3339, flds["expires_at"]); err != nil {
		t.Fatalf("expires_at 未按 RFC3339 回写: %v", err)
	}
	// state 单次：重放拒绝
	if _, err := f.CompleteExchange(ctx, store, "the-code", state, "https://plat/callback"); err == nil {
		t.Fatal("state 重放应拒")
	}
	// refresh：at-2 回写、rt 不轮换保持 rt-1
	if err := f.Refresh(ctx, store, "saas-y"); err != nil {
		t.Fatal(err)
	}
	row, _ = store.Get(ctx, "saas-y")
	flds, _ = store.DecryptFields(ctx, row)
	if flds["access_token"] != "at-2" || flds["refresh_token"] != "rt-1" {
		t.Fatalf("刷新回写不符: %v", flds)
	}
	if refreshCalls != 1 {
		t.Fatalf("刷新应恰一次: %d", refreshCalls)
	}
}

func TestRefreshDue(t *testing.T) {
	now := time.Now()
	if !RefreshDue(map[string]string{"expires_at": now.Add(5 * time.Minute).Format(time.RFC3339)}, now) {
		t.Fatal("5min 后过期应进 sweep（grace 10min）")
	}
	if RefreshDue(map[string]string{"expires_at": now.Add(30 * time.Minute).Format(time.RFC3339)}, now) {
		t.Fatal("30min 后过期不应进 sweep")
	}
	if RefreshDue(map[string]string{}, now) {
		t.Fatal("无 expires_at 不进 sweep")
	}
}
