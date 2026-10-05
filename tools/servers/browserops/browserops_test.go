package browserops

// browserops 单测（批次一百四十八）：守卫（scheme 白名单/超时钳制/数值钳制）+
// 失败路径（坏 BQ_BROWSER_PATH 拉起显形）+ env 门控真浏览器全链
//（BQ_BROWSER_TEST=1 且本机有 Chromium 才跑：open→content→eval→type/click→
// screenshot→tabs→close 全环）。信封形态：structuredContent=载荷直出
//（serverkit.Structured→result.Marshal）。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
)

func strReq(args map[string]string) mcp.CallToolRequest {
	var req mcp.CallToolRequest
	am := map[string]any{}
	for k, v := range args {
		am[k] = v
	}
	req.Params.Arguments = am
	return req
}

// fields 解 structuredContent 载荷（载荷直出形态）。
func fields(t *testing.T, res *mcp.CallToolResult) map[string]any {
	t.Helper()
	if res.IsError {
		msg := ""
		if len(res.Content) > 0 {
			if tc, ok := res.Content[0].(mcp.TextContent); ok {
				msg = tc.Text
			}
		}
		t.Fatalf("工具错误响应: %s", msg)
	}
	out := map[string]any{}
	if err := json.Unmarshal(res.RawStructuredContent, &out); err != nil {
		t.Fatalf("structuredContent 非法: %v", err)
	}
	return out
}

func s(out map[string]any, key string) string {
	v, _ := out[key].(string)
	return v
}

func TestNormalizeURL(t *testing.T) {
	for _, ok := range []string{
		"https://example.com/a?b=1", "http://127.0.0.1:9090/console", " https://x.cn ",
	} {
		if _, err := normalizeURL(ok); err != nil {
			t.Fatalf("应放行 %q: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"", "file:///etc/passwd", "ftp://x/y", "javascript:alert(1)", "data:text/html,x", "https://",
	} {
		if _, err := normalizeURL(bad); err == nil {
			t.Fatalf("应拒绝 %q", bad)
		}
	}
}

func TestClampHelpers(t *testing.T) {
	if d, _ := clampTimeout("", 45*time.Second, 120*time.Second); d != 45*time.Second {
		t.Fatalf("缺省档错: %v", d)
	}
	if d, _ := clampTimeout("300", 45*time.Second, 120*time.Second); d != 120*time.Second {
		t.Fatalf("上限钳制错: %v", d)
	}
	if d, _ := clampTimeout("abc", 45*time.Second, 120*time.Second); d != 45*time.Second {
		t.Fatalf("非法入参应落缺省: %v", d)
	}
	if got := clampInt("60000", 8000, 100, 50000); got != 50000 {
		t.Fatalf("int 上限钳制错: %d", got)
	}
	if got := clampInt("junk", 8000, 100, 50000); got != 8000 {
		t.Fatalf("int 非法应落缺省: %d", got)
	}
	if !wantBool("true") || !wantBool("1") || wantBool("false") {
		t.Fatal("wantBool 判定错")
	}
	if got := truncateRunes(strings.Repeat("测", 100), 10); len([]rune(got)) != 10+len([]rune("…（截断）")) {
		t.Fatalf("rune 截断错: %d", len([]rune(got)))
	}
}

// TestBrowserLaunchFailVisible 坏二进制路径 → 拉起失败显形（不静默挂死；独立
// manager 避免污染全局实例）。
func TestBrowserLaunchFailVisible(t *testing.T) {
	old := osGetenv
	osGetenv = func(key string) string {
		if key == "BQ_BROWSER_PATH" {
			return "/nonexistent/chromium-binary"
		}
		return ""
	}
	defer func() { osGetenv = old }()

	mgr := &manager{tabs: map[string]*tabEntry{}}
	if _, err := mgr.ensureBrowser(); err == nil {
		t.Fatal("坏二进制应显形失败")
	}
	// getTab 未知 id 显形（守卫口径）。
	if _, err := mgr.getTab("t99"); err == nil {
		t.Fatal("未知 tab 应显形")
	}
}

// TestBrowserFullChain 真浏览器全链（env 门控：BQ_BROWSER_TEST=1 + BQ_BROWSER_PATH
// 或系统 Chromium；页面带输入+按钮回执，验证 open→content→eval→type/click→
// screenshot→tabs→close 全环）。
func TestBrowserFullChain(t *testing.T) {
	if os.Getenv("BQ_BROWSER_TEST") != "1" {
		t.Skip("BQ_BROWSER_TEST=1 且本机有 Chromium 才跑（真浏览器全链）")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<!doctype html><html><head><title>BQ-E2E 页</title></head><body>
<h1 id="h">诊断目标页</h1><p id="p">hello-browser</p>
<input id="q"/><button id="go" onclick="document.getElementById('p').textContent='clicked-'+document.getElementById('q').value">go</button>
</body></html>`))
	}))
	defer srv.Close()

	// open。
	openRes, _ := m.openHandler()(context.Background(), strReq(map[string]string{"url": srv.URL + "/app"}))
	if openRes.IsError {
		t.Fatalf("open 失败: %v", fields(t, openRes))
	}
	tabID := s(fields(t, openRes), "tab_id")
	if tabID == "" {
		t.Fatal("open 应返回 tab_id")
	}

	// content。
	cRes, _ := m.contentHandler()(context.Background(), strReq(map[string]string{"tab_id": tabID}))
	cf := fields(t, cRes)
	if cRes.IsError || !strings.Contains(s(cf, "text"), "hello-browser") {
		t.Fatalf("content 应含标记文本: %v", cf)
	}

	// eval（算术）。
	eRes, _ := m.evalHandler()(context.Background(), strReq(map[string]string{
		"tab_id": tabID, "expression": "6*7",
	}))
	ef := fields(t, eRes)
	if eRes.IsError || !strings.Contains(s(ef, "value_json"), "42") {
		t.Fatalf("eval 6*7 应得 42: %v", ef)
	}

	// type + click 联动（按钮回执改写正文）。
	_, _ = m.typeHandler()(context.Background(), strReq(map[string]string{
		"tab_id": tabID, "selector": "#q", "text": "bianque",
	}))
	_, _ = m.clickHandler()(context.Background(), strReq(map[string]string{
		"tab_id": tabID, "selector": "#go",
	}))
	c2, _ := m.contentHandler()(context.Background(), strReq(map[string]string{"tab_id": tabID}))
	if !strings.Contains(s(fields(t, c2), "text"), "clicked-bianque") {
		t.Fatalf("click 联动应改写正文: %v", fields(t, c2))
	}

	// screenshot（全页 jpeg，base64 非空）。
	sRes, _ := m.screenshotHandler()(context.Background(), strReq(map[string]string{"tab_id": tabID}))
	sf := fields(t, sRes)
	if sRes.IsError || len(s(sf, "base64")) < 100 {
		t.Fatalf("screenshot 应有有效产物: %v", sf)
	}

	// tabs 在册 + close 摘除。
	tRes, _ := m.tabsHandler()(context.Background(), strReq(nil))
	if raw, _ := json.Marshal(fields(t, tRes)); !strings.Contains(string(raw), tabID) {
		t.Fatal("tabs 应在册")
	}
	_, _ = m.closeHandler()(context.Background(), strReq(map[string]string{"tab_id": tabID}))
	t2, _ := m.tabsHandler()(context.Background(), strReq(nil))
	if raw, _ := json.Marshal(fields(t, t2)); strings.Contains(string(raw), tabID) {
		t.Fatal("close 后应摘除")
	}
}
