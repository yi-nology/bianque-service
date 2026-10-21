package fakeidp

// fakeidp_test.go — 假 IdP + MCP streamable 端点夹具（internal/e2etool/fakeidp）的行为钉子。
//
// 夹具语义是「已知的、被文档化的松语义」：/authorize 只认 redirect_uri 非空 +
// client_id != "__missing__"；/token 只认 POST + grant_type/code 非空
// （code_verifier 根本不校验、授权码也不一次性）。本文件把这些松语义逐条钉死，
// 使将来的改动必须显式，而不是被无声改掉：
//   - /mcp 的 Bearer 门（缺头/错 token → 401，正确 → JSON-RPC Initialize 结果）；
//   - /oauth/metadata 的四类端点与三类 supported 数组；
//   - /authorize 的 invalid_client 分支、Location 分隔符分支（? vs &）、state 转义；
//   - /token 的方法门（仅 POST）、grant 门、成功响应的三字段；
//   - 兜底路径统一 404 {"error":"not_found"}。
//
// 只加测试，不改生产代码。

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// plainClient 直连本地夹具（禁用环境代理，避免 HTTP_PROXY 干扰回环请求）。
var plainClient = &http.Client{
	Timeout:   10 * time.Second,
	Transport: &http.Transport{Proxy: nil},
}

// noRedirectClient 用于 /authorize——夹具 302 到外部地址，必须不跟随。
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

// startFakeIDP 起真实夹具（Main 里 ListenAndServe 阻塞 ⇒ 放 goroutine，轮询就绪），
// 返回 base URL。参数形态与 Main 一致：端口由本函数给定，extra 可带 token。
func startFakeIDP(t *testing.T, extra ...string) string {
	t.Helper()
	lastErr := ""
	for attempt := 0; attempt < 3; attempt++ {
		addr := freeAddr(t)
		port := addr[strings.LastIndex(addr, ":")+1:]
		args := append([]string{port}, extra...)
		done := make(chan int, 1)
		go func() { done <- Main(args) }()
		base := "http://" + addr
		deadline := time.Now().Add(10 * time.Second)
		ready := false
		for time.Now().Before(deadline) && !ready {
			select {
			case code := <-done:
				lastErr = fmt.Sprintf("端口 %s 启动即退出（码 %d）", addr, code)
				deadline = time.Now() // 跳出内层等待，换端口重试
			default:
			}
			resp, err := plainClient.Get(base + "/oauth/metadata")
			if err == nil {
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					ready = true
				}
			}
			if !ready {
				time.Sleep(20 * time.Millisecond)
			}
		}
		if ready {
			return base
		}
	}
	t.Fatalf("fakeidp 未在超时内就绪: %s", lastErr)
	return ""
}

// getJSON 取 JSON 响应并解析（同时钉死状态码）。
func getJSON(t *testing.T, url string, out any) *http.Response {
	t.Helper()
	resp, err := plainClient.Get(url)
	if err != nil {
		t.Fatalf("GET %s 失败: %v", url, err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s 状态码应 200: got %d body=%s", url, resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, out); err != nil {
		t.Fatalf("GET %s 响应非 JSON: %v (%s)", url, err, body)
	}
	return resp
}

// postForm 以 x-www-form-urlencoded 提交表单。
func postForm(t *testing.T, url string, form url.Values) (*http.Response, []byte) {
	t.Helper()
	resp, err := plainClient.PostForm(url, form)
	if err != nil {
		t.Fatalf("POST %s 失败: %v", url, err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp, body
}

// authorizeHit 打一次 /authorize（不跟随 302），回传响应、响应体与 Location。
func authorizeHit(t *testing.T, base string, q url.Values) (*http.Response, []byte, string) {
	t.Helper()
	resp, err := noRedirectClient.Get(base + "/authorize?" + q.Encode())
	if err != nil {
		t.Fatalf("GET /authorize 失败: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp, body, resp.Header.Get("Location")
}

// assertErrorBody 钉死 {"error": "<code>"} 的错误体形态。
func assertErrorBody(t *testing.T, body []byte, want string) {
	t.Helper()
	var out map[string]string
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("错误响应非 JSON: %v (%s)", err, body)
	}
	if out["error"] != want {
		t.Fatalf("error 码错: got %q want %q (body=%s)", out["error"], want, body)
	}
}

// TestFakeIDPMCPRequiresBearer 钉死 /mcp 的 Bearer 门与 JSON-RPC Initialize 结果。
func TestFakeIDPMCPRequiresBearer(t *testing.T) {
	const token = "at-test-token"
	base := startFakeIDP(t, token)

	// 无 Authorization 头 → 401 且无响应体
	resp, err := plainClient.Get(base + "/mcp")
	if err != nil {
		t.Fatalf("GET /mcp 失败: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("无 Authorization 头应 401: got %d", resp.StatusCode)
	}
	if len(body) != 0 {
		t.Fatalf("401 响应体应为空: %q", body)
	}

	// Bearer 错 → 401
	req, err := http.NewRequest(http.MethodGet, base+"/mcp", nil)
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	req.Header.Set("Authorization", "Bearer wrong-token")
	resp2, err := plainClient.Do(req)
	if err != nil {
		t.Fatalf("GET /mcp 失败: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("Bearer 错应 401: got %d", resp2.StatusCode)
	}
	if len(body2) != 0 {
		t.Fatalf("401 响应体应为空: %q", body2)
	}

	// Bearer 正确 → 200 + JSON-RPC Initialize 结果
	req3, err := http.NewRequest(http.MethodGet, base+"/mcp", nil)
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	req3.Header.Set("Authorization", "Bearer "+token)
	resp3, err := plainClient.Do(req3)
	if err != nil {
		t.Fatalf("GET /mcp 失败: %v", err)
	}
	body3, _ := io.ReadAll(resp3.Body)
	_ = resp3.Body.Close()
	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("Bearer 正确应 200: got %d body=%s", resp3.StatusCode, body3)
	}
	if ct := resp3.Header.Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type 应为 application/json: got %q", ct)
	}
	var rpc struct {
		JSONRPC string `json:"jsonrpc"`
		ID      int    `json:"id"`
		Result  struct {
			ProtocolVersion string `json:"protocolVersion"`
			Capabilities    struct {
				Tools map[string]any `json:"tools"`
			} `json:"capabilities"`
			ServerInfo struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"serverInfo"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body3, &rpc); err != nil {
		t.Fatalf("/mcp 响应非 JSON: %v (%s)", err, body3)
	}
	if rpc.JSONRPC != "2.0" {
		t.Fatalf("jsonrpc 应为 2.0: got %q", rpc.JSONRPC)
	}
	if rpc.ID != 1 {
		t.Fatalf("id 应为 1: got %d", rpc.ID)
	}
	if rpc.Result.ProtocolVersion != "2024-11-05" {
		t.Fatalf("protocolVersion 错: %q", rpc.Result.ProtocolVersion)
	}
	if rpc.Result.Capabilities.Tools == nil {
		t.Fatal("capabilities.tools 应为空对象而非 null")
	}
	if len(rpc.Result.Capabilities.Tools) != 0 {
		t.Fatalf("capabilities.tools 应为空: %+v", rpc.Result.Capabilities.Tools)
	}
	if !strings.Contains(string(body3), `"tools":{}`) {
		t.Fatalf("capabilities.tools 应序列化为空对象: %s", body3)
	}
	if rpc.Result.ServerInfo.Name != "fake-mcp" {
		t.Fatalf("serverInfo.name 错: %q", rpc.Result.ServerInfo.Name)
	}
	if rpc.Result.ServerInfo.Version != "1.0" {
		t.Fatalf("serverInfo.version 错: %q", rpc.Result.ServerInfo.Version)
	}
}

// TestFakeIDPOAuthMetadata 钉死授权服务器元数据的四类端点与三类 supported 数组。
func TestFakeIDPOAuthMetadata(t *testing.T) {
	base := startFakeIDP(t, "at-token")
	var doc struct {
		Issuer                        string   `json:"issuer"`
		AuthorizationEndpoint         string   `json:"authorization_endpoint"`
		TokenEndpoint                 string   `json:"token_endpoint"`
		ResponseTypesSupported        []string `json:"response_types_supported"`
		GrantTypesSupported           []string `json:"grant_types_supported"`
		CodeChallengeMethodsSupported []string `json:"code_challenge_methods_supported"`
	}
	getJSON(t, base+"/oauth/metadata", &doc)
	if doc.Issuer != base {
		t.Fatalf("issuer 错: got %q want %q", doc.Issuer, base)
	}
	if doc.AuthorizationEndpoint != base+"/authorize" {
		t.Fatalf("authorization_endpoint 错: %q", doc.AuthorizationEndpoint)
	}
	if doc.TokenEndpoint != base+"/token" {
		t.Fatalf("token_endpoint 错: %q", doc.TokenEndpoint)
	}
	if got := strings.Join(doc.ResponseTypesSupported, ","); got != "code" {
		t.Fatalf("response_types_supported 错: %q", got)
	}
	if got := strings.Join(doc.GrantTypesSupported, ","); got != "authorization_code" {
		t.Fatalf("grant_types_supported 错: %q", got)
	}
	if got := strings.Join(doc.CodeChallengeMethodsSupported, ","); got != "S256" {
		t.Fatalf("code_challenge_methods_supported 错: %q", got)
	}
}

// TestFakeIDPAuthorizeRejectsInvalidClient 钉死 /authorize 的两个 400 分支：
// redirect_uri 为空、client_id == "__missing__"（夹具唯一的 client_id 校验形态）。
func TestFakeIDPAuthorizeRejectsInvalidClient(t *testing.T) {
	base := startFakeIDP(t, "at-token")

	// 缺 redirect_uri
	resp, body, _ := authorizeHit(t, base, url.Values{"client_id": {"bianque"}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("缺 redirect_uri 应 400: got %d", resp.StatusCode)
	}
	assertErrorBody(t, body, "invalid_client")

	// client_id == "__missing__"
	resp2, body2, _ := authorizeHit(t, base, url.Values{
		"redirect_uri": {"http://app.example/cb"},
		"client_id":    {"__missing__"},
	})
	if resp2.StatusCode != http.StatusBadRequest {
		t.Fatalf("client_id=__missing__ 应 400: got %d", resp2.StatusCode)
	}
	assertErrorBody(t, body2, "invalid_client")
}

// TestFakeIDPAuthorizeAcceptsAnyOtherClientID 钉死「除 __missing__ 外一律放行」的松语义。
func TestFakeIDPAuthorizeAcceptsAnyOtherClientID(t *testing.T) {
	base := startFakeIDP(t, "at-token")
	for _, cid := range []string{"bianque", "whatever", ""} {
		resp, _, loc := authorizeHit(t, base, url.Values{
			"redirect_uri": {"http://app.example/cb"},
			"client_id":    {cid},
		})
		if resp.StatusCode != http.StatusFound {
			t.Fatalf("client_id=%q 应放行 302: got %d", cid, resp.StatusCode)
		}
		if !strings.HasPrefix(loc, "http://app.example/cb?code=fake-code") {
			t.Fatalf("Location 形态错: %q", loc)
		}
	}
}

// TestFakeIDPAuthorizeLocationSeparator 钉死 Location 的分隔符分支：
// redirect_uri 不含 ? 用 ?，已含 ? 用 &。
func TestFakeIDPAuthorizeLocationSeparator(t *testing.T) {
	base := startFakeIDP(t, "at-token")
	cases := []struct {
		name        string
		redirectURI string
		wantPrefix  string
	}{
		{"redirect_uri 无 query 用 ?", "http://app.example/cb", "http://app.example/cb?code=fake-code&state="},
		{"redirect_uri 已含 query 用 &", "http://app.example/cb?foo=bar", "http://app.example/cb?foo=bar&code=fake-code&state="},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, _, loc := authorizeHit(t, base, url.Values{
				"redirect_uri": {tc.redirectURI},
				"client_id":    {"bianque"},
				"state":        {"st-1"},
			})
			if resp.StatusCode != http.StatusFound {
				t.Fatalf("应 302: got %d", resp.StatusCode)
			}
			if !strings.HasPrefix(loc, tc.wantPrefix) {
				t.Fatalf("Location 分隔符错: got %q want prefix %q", loc, tc.wantPrefix)
			}
			if !strings.HasSuffix(loc, "state=st-1") {
				t.Fatalf("Location 缺 state: %q", loc)
			}
		})
	}
}

// TestFakeIDPAuthorizeEscapesState 钉死 state 走 url.QueryEscape（空格 → +，& → %26）。
func TestFakeIDPAuthorizeEscapesState(t *testing.T) {
	base := startFakeIDP(t, "at-token")
	resp, _, loc := authorizeHit(t, base, url.Values{
		"redirect_uri": {"http://app.example/cb"},
		"client_id":    {"bianque"},
		"state":        {"st 1&x=y"},
	})
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("应 302: got %d", resp.StatusCode)
	}
	if !strings.HasSuffix(loc, "state=st+1%26x%3Dy") {
		t.Fatalf("state 未按 url.QueryEscape 转义: %q", loc)
	}
}

// TestFakeIDPTokenRejectsNonPost 钉死 /token 只认 POST（非 POST → 404 not_found）。
func TestFakeIDPTokenRejectsNonPost(t *testing.T) {
	base := startFakeIDP(t, "at-token")
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		req, err := http.NewRequest(method, base+"/token", nil)
		if err != nil {
			t.Fatalf("构造请求失败: %v", err)
		}
		resp, err := plainClient.Do(req)
		if err != nil {
			t.Fatalf("%s /token 失败: %v", method, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s /token 应 404: got %d", method, resp.StatusCode)
		}
		assertErrorBody(t, body, "not_found")
	}
}

// TestFakeIDPTokenRejectsBadGrant 钉死 grant_type/code 两道门 → 400 invalid_grant。
func TestFakeIDPTokenRejectsBadGrant(t *testing.T) {
	base := startFakeIDP(t, "at-token")
	cases := []struct {
		name string
		form url.Values
	}{
		{"grant_type 非 authorization_code", url.Values{"grant_type": {"refresh_token"}, "code": {"fake-code"}}},
		{"缺 grant_type", url.Values{"code": {"fake-code"}}},
		{"缺 code", url.Values{"grant_type": {"authorization_code"}}},
		{"code 空串", url.Values{"grant_type": {"authorization_code"}, "code": {""}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := postForm(t, base+"/token", tc.form)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("应 400: got %d body=%s", resp.StatusCode, body)
			}
			assertErrorBody(t, body, "invalid_grant")
		})
	}
}

// TestFakeIDPTokenIssuesAccessToken 钉死 /token 成功响应的三字段与 JSON 头，
// 并钉住「夹具不实现授权码一次性」——同一 code 可反复兑换（一次性语义由调用方断言）。
func TestFakeIDPTokenIssuesAccessToken(t *testing.T) {
	const token = "at-issued-token"
	base := startFakeIDP(t, token)
	form := url.Values{"grant_type": {"authorization_code"}, "code": {"fake-code"}}

	for i := 0; i < 2; i++ {
		resp, body := postForm(t, base+"/token", form)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("第 %d 次兑换应 200: got %d body=%s", i+1, resp.StatusCode, body)
		}
		if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
			t.Fatalf("Content-Type 应为 application/json: got %q", ct)
		}
		if cl := resp.Header.Get("Content-Length"); cl != fmt.Sprint(len(body)) {
			t.Fatalf("Content-Length 错: got %q want %d", cl, len(body))
		}
		var out struct {
			AccessToken string `json:"access_token"`
			TokenType   string `json:"token_type"`
			ExpiresIn   int    `json:"expires_in"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("token 响应非 JSON: %v (%s)", err, body)
		}
		if out.AccessToken != token {
			t.Fatalf("access_token 错: got %q want %q", out.AccessToken, token)
		}
		if out.TokenType != "Bearer" {
			t.Fatalf("token_type 错: %q", out.TokenType)
		}
		if out.ExpiresIn != 3600 {
			t.Fatalf("expires_in 错: got %d want 3600", out.ExpiresIn)
		}
	}
}

// TestFakeIDPFallbackReturnsNotFound 钉死兜底路径统一 404 {"error":"not_found"}。
func TestFakeIDPFallbackReturnsNotFound(t *testing.T) {
	base := startFakeIDP(t, "at-token")
	for _, path := range []string{"/", "/nope", "/mcp/extra", "/token/extra"} {
		resp, err := plainClient.Get(base + path)
		if err != nil {
			t.Fatalf("GET %s 失败: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("GET %s 应 404: got %d", path, resp.StatusCode)
		}
		assertErrorBody(t, body, "not_found")
	}
}

// TestFakeIDPDefaultTokenWhenTokenArgOmitted 钉死「只给端口时 token 取缺省 at-fake-token」。
func TestFakeIDPDefaultTokenWhenTokenArgOmitted(t *testing.T) {
	base := startFakeIDP(t)

	req, err := http.NewRequest(http.MethodGet, base+"/mcp", nil)
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	req.Header.Set("Authorization", "Bearer at-fake-token")
	resp, err := plainClient.Do(req)
	if err != nil {
		t.Fatalf("GET /mcp 失败: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("缺省 token 应放行 200: got %d body=%s", resp.StatusCode, body)
	}

	req2, err := http.NewRequest(http.MethodGet, base+"/mcp", nil)
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	req2.Header.Set("Authorization", "Bearer at-fake-token-typo")
	resp2, err := plainClient.Do(req2)
	if err != nil {
		t.Fatalf("GET /mcp 失败: %v", err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("非缺省 token 应 401: got %d", resp2.StatusCode)
	}
}

// TestFakeIDPMainReturnsExitCodeWhenAddressTaken 钉死监听失败时 Main 的退出码 1。
func TestFakeIDPMainReturnsExitCodeWhenAddressTaken(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("占位监听失败: %v", err)
	}
	defer func() { _ = ln.Close() }()
	port := ln.Addr().String()[strings.LastIndex(ln.Addr().String(), ":")+1:]
	if code := Main([]string{port, "at-token"}); code != 1 {
		t.Fatalf("监听失败时 Main 应返回 1: got %d", code)
	}
}
