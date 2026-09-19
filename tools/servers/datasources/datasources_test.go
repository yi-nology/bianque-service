package datasources

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
)

// 测试策略：handler 构造器直调 + httptest 假上游（断言 URL/头/透传/错误信封）。

func callReq(name string, args map[string]any) mcp.CallToolRequest {
	return mcp.CallToolRequest{Params: mcp.CallToolParams{Name: name, Arguments: args}}
}

func textOf(t *testing.T, res *mcp.CallToolResult, err error) string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	tc, ok := res.Content[0].(mcp.TextContent)
	if !ok {
		t.Fatalf("应文本内容: %+v", res.Content)
	}
	return tc.Text
}

func TestPromQueryAndAuthHeaders(t *testing.T) {
	var gotPath, gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.RequestURI(), r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"status":"success","data":{"result":[]}}`))
	}))
	defer upstream.Close()

	dir := t.TempDir()
	cfg := "datasources:\n  prometheus:\n    url: " + upstream.URL + "\n    headers:\n      Authorization: Bearer tok-1\n"
	if err := os.WriteFile(filepath.Join(dir, "ds.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BQ_DATASOURCES_CONFIG", filepath.Join(dir, "ds.yaml"))

	res, herr := makePromHandler()(context.Background(), callReq("prom_query", map[string]any{"expr": "up == 0"}))
	txt := textOf(t, res, herr)
	if !strings.Contains(txt, `"status":"success"`) {
		t.Fatalf("应透传上游 JSON: %s", txt)
	}
	if gotPath != "/api/v1/query?query=up+%3D%3D+0" {
		t.Fatalf("查询串错: %s", gotPath)
	}
	if gotAuth != "Bearer tok-1" {
		t.Fatalf("声明头未带上: %q", gotAuth)
	}
}

func TestUnconfiguredReportsError(t *testing.T) {
	t.Setenv("BQ_DATASOURCES_CONFIG", filepath.Join(t.TempDir(), "absent.yaml"))
	res, herr := makeAMHandler()(context.Background(), callReq("am_alerts", nil))
	txt := textOf(t, res, herr)
	if !strings.Contains(txt, "未配置") {
		t.Fatalf("未配置应报错信封: %s", txt)
	}
}

func TestUpstreamErrorEnvelope(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`denied`))
	}))
	defer upstream.Close()
	dir := t.TempDir()
	cfg := "datasources:\n  alertmanager:\n    url: " + upstream.URL + "\n"
	if err := os.WriteFile(filepath.Join(dir, "ds.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BQ_DATASOURCES_CONFIG", filepath.Join(dir, "ds.yaml"))
	res, herr := makeAMHandler()(context.Background(), callReq("am_alerts", nil))
	txt := textOf(t, res, herr)
	if !strings.Contains(txt, "上游 403") {
		t.Fatalf("非 2xx 应报错信封: %s", txt)
	}
}

func TestNMSDefaultStatusAndToken(t *testing.T) {
	var gotPath, gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.RequestURI(), r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"dat":[]}`))
	}))
	defer upstream.Close()
	dir := t.TempDir()
	cfg := "datasources:\n  nightingale:\n    url: " + upstream.URL + "\n    token: nms-tok\n"
	if err := os.WriteFile(filepath.Join(dir, "ds.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BQ_DATASOURCES_CONFIG", filepath.Join(dir, "ds.yaml"))
	res, herr := makeNMSHandler()(context.Background(), callReq("nms_alerts", nil))
	txt := textOf(t, res, herr)
	if !strings.Contains(txt, `"dat":[]`) || gotAuth != "Bearer nms-tok" ||
		gotPath != "/api/n9e/v1/alert-cur-events?status=firing" {
		t.Fatalf("夜莺默认 firing+token 错: path=%s auth=%q out=%s", gotPath, gotAuth, txt)
	}
}
