package datasources

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"

	"git.enjoye.top/enjoydream/bianque/internal/egress"
)

// 测试策略：handler 构造器直调 + httptest 假上游（断言 URL/头/透传/错误信封）。

// TestMain 切到测试夹具放行面：本包的假上游都跑在 httptest（127.0.0.1），
// 生产放行面（回环拒）会让全部用例假红——与 internal/search 的 WithTestFixture
// 同一缝（egress.TestFixture：放行回环，链路本地/云元数据/保留段仍拒）。
func TestMain(m *testing.M) {
	policy = egress.TestFixture()
	httpClient = policy.MustClient(&http.Client{Timeout: 30 * time.Second})
	os.Exit(m.Run())
}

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

// 批次九十：loki_query_range——query 转义+limit/since 缺省+token 头；start/end 纳秒窗≈1h。
func TestLokiQueryRange(t *testing.T) {
	var gotPath, gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.RequestURI(), r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"streams","result":[]}}`))
	}))
	defer upstream.Close()
	dir := t.TempDir()
	cfg := "datasources:\n  loki:\n    url: " + upstream.URL + "\n    token: lk-tok\n"
	if err := os.WriteFile(filepath.Join(dir, "ds.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BQ_DATASOURCES_CONFIG", filepath.Join(dir, "ds.yaml"))
	res, herr := makeLokiHandler()(context.Background(), callReq("loki_query_range",
		map[string]any{"query": `{job="varlogs"} |= "OOMKill"`, "limit": float64(10)}))
	txt := textOf(t, res, herr)
	if !strings.Contains(txt, `"resultType"`) {
		t.Fatalf("应透传上游 JSON: %s", txt)
	}
	if !strings.HasPrefix(gotPath, `/loki/api/v1/query_range?query=%7Bjob%3D%22varlogs%22%7D+%7C%3D+%22OOMKill%22&limit=10&start=`) {
		t.Fatalf("查询路径错: %s", gotPath)
	}
	if gotAuth != "Bearer lk-tok" {
		t.Fatalf("token 未带上: %q", gotAuth)
	}
	var start, end int64
	i := strings.Index(gotPath, "&start=")
	j := strings.Index(gotPath, "&end=")
	if i < 0 || j < 0 {
		t.Fatalf("缺 start/end: %s", gotPath)
	}
	start, _ = strconv.ParseInt(gotPath[i+7:j], 10, 64)
	end, _ = strconv.ParseInt(gotPath[j+5:], 10, 64)
	if d := time.Duration(end - start); d < 55*time.Minute || d > 65*time.Minute {
		t.Fatalf("缺省窗应≈1h: %v", d)
	}
}

func TestLokiLabels(t *testing.T) {
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.RequestURI()
		_, _ = w.Write([]byte(`{"status":"success","data":["job","host"]}`))
	}))
	defer upstream.Close()
	dir := t.TempDir()
	cfg := "datasources:\n  loki:\n    url: " + upstream.URL + "\n"
	if err := os.WriteFile(filepath.Join(dir, "ds.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BQ_DATASOURCES_CONFIG", filepath.Join(dir, "ds.yaml"))
	res, herr := makeLokiLabelsHandler()(context.Background(), callReq("loki_labels", nil))
	txt := textOf(t, res, herr)
	if gotPath != "/loki/api/v1/labels" || !strings.Contains(txt, `"host"`) {
		t.Fatalf("labels 路径/透传错: path=%s out=%s", gotPath, txt)
	}
}

// 批次九十：es_search——URI search 无 body；index/size/sort 组装与 `..` 消毒。
func TestESSearch(t *testing.T) {
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.RequestURI()
		_, _ = w.Write([]byte(`{"took":1,"hits":{"total":{"value":0},"hits":[]}}`))
	}))
	defer upstream.Close()
	dir := t.TempDir()
	cfg := "datasources:\n  elastic:\n    url: " + upstream.URL + "\n    token: es-tok\n"
	if err := os.WriteFile(filepath.Join(dir, "ds.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BQ_DATASOURCES_CONFIG", filepath.Join(dir, "ds.yaml"))
	res, herr := makeESHandler()(context.Background(), callReq("es_search", map[string]any{
		"q": "status:500", "index": "../secret", "size": float64(10), "sort": "@timestamp:desc"}))
	txt := textOf(t, res, herr)
	if !strings.Contains(txt, `"hits"`) {
		t.Fatalf("应透传上游 JSON: %s", txt)
	}
	if gotPath != "/secret/_search?q=status%3A500&size=10&sort=%40timestamp%3Adesc" {
		t.Fatalf("URI search 组装/消毒错: %s", gotPath)
	}
	// 缺 index → _all；size 非法回退 50
	res, herr = makeESHandler()(context.Background(), callReq("es_search", map[string]any{"q": "up"}))
	if herr != nil {
		t.Fatal(herr)
	}
	if tc := res.Content[0].(mcp.TextContent); !strings.Contains(tc.Text, `"hits"`) || gotPath != "/_all/_search?q=up&size=50" {
		t.Fatalf("缺省 index/size 错: path=%s", gotPath)
	}
}

// 批次九十：ConfiguredSources 自检面——配置了哪些源如实报，未配置=空。
func TestConfiguredSources(t *testing.T) {
	t.Setenv("BQ_DATASOURCES_CONFIG", filepath.Join(t.TempDir(), "absent.yaml"))
	if got := ConfiguredSources(); len(got) != 0 {
		t.Fatalf("未配置应空: %v", got)
	}
	dir := t.TempDir()
	cfg := "datasources:\n  loki:\n    url: http://loki:3100\n"
	if err := os.WriteFile(filepath.Join(dir, "ds.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BQ_DATASOURCES_CONFIG", filepath.Join(dir, "ds.yaml"))
	if got := ConfiguredSources(); len(got) != 1 || got[0] != "loki" {
		t.Fatalf("应只报 loki: %v", got)
	}
}

// n8n 源（n8n-ops 包批次）：token→X-N8N-API-KEY 头映射、列表/详情路径、status/workflowId
// 过滤串、路径段消毒；显式 headers 优先于 token 映射。
func TestN8nAuthHeaderAndPaths(t *testing.T) {
	var gotPath, gotKey, gotBearer string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.RequestURI()
		gotKey = r.Header.Get("X-N8N-API-KEY")
		gotBearer = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"data":[],"nextCursor":null}`))
	}))
	defer upstream.Close()

	dir := t.TempDir()
	cfg := "datasources:\n  n8n:\n    url: " + upstream.URL + "\n    token: nk-1\n"
	if err := os.WriteFile(filepath.Join(dir, "ds.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BQ_DATASOURCES_CONFIG", filepath.Join(dir, "ds.yaml"))

	res, herr := makeN8nWorkflowsHandler()(context.Background(), callReq("n8n_list_workflows", map[string]any{"limit": 200, "tag": "prod"}))
	if txt := textOf(t, res, herr); !strings.Contains(txt, `"data":[]`) {
		t.Fatalf("应透传上游 JSON: %s", txt)
	}
	if gotPath != "/api/v1/workflows?limit=100&tag=prod" {
		t.Fatalf("列表路径/钳制错: %s", gotPath)
	}
	if gotKey != "nk-1" || gotBearer != "" {
		t.Fatalf("token 应映射为 X-N8N-API-KEY 而非 Bearer: key=%q auth=%q", gotKey, gotBearer)
	}

	makeN8nExecutionsHandler()(context.Background(), callReq("n8n_list_executions", map[string]any{"status": "error", "workflow_id": "w1"}))
	if gotPath != "/api/v1/executions?limit=20&status=error&workflowId=w1" {
		t.Fatalf("执行列表过滤串错: %s", gotPath)
	}

	makeN8nExecutionHandler()(context.Background(), callReq("n8n_get_execution", map[string]any{"id": "../../etc"}))
	if gotPath != "/api/v1/executions/etc" {
		t.Fatalf("路径段消毒错: %s", gotPath)
	}

	makeN8nWorkflowHandler()(context.Background(), callReq("n8n_get_workflow", map[string]any{"id": "3VI4CsipAhVfi5x8"}))
	if gotPath != "/api/v1/workflows/3VI4CsipAhVfi5x8" {
		t.Fatalf("工作流详情路径错: %s", gotPath)
	}
}

// 显式 headers 优先于 token 映射；未配置报「未配置」信封。
func TestN8nExplicitHeaderWinsAndUnconfigured(t *testing.T) {
	var gotKey string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-N8N-API-KEY")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer upstream.Close()

	dir := t.TempDir()
	cfg := "datasources:\n  n8n:\n    url: " + upstream.URL + "\n    token: nk-1\n    headers:\n      X-N8N-API-KEY: explicit-2\n"
	if err := os.WriteFile(filepath.Join(dir, "ds.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BQ_DATASOURCES_CONFIG", filepath.Join(dir, "ds.yaml"))
	if _, herr := makeN8nWorkflowsHandler()(context.Background(), callReq("n8n_list_workflows", nil)); herr != nil {
		t.Fatal(herr)
	}
	if gotKey != "explicit-2" {
		t.Fatalf("显式 headers 应优先: %q", gotKey)
	}

	if err := os.WriteFile(filepath.Join(dir, "empty.yaml"), []byte("datasources:\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BQ_DATASOURCES_CONFIG", filepath.Join(dir, "empty.yaml"))
	res, herr := makeN8nWorkflowsHandler()(context.Background(), callReq("n8n_list_workflows", nil))
	if txt := textOf(t, res, herr); !strings.Contains(txt, "未配置") {
		t.Fatalf("未配置应报信封: %s", txt)
	}
}

// TestProductionPolicyPins 钉住**生产**放行面（egress.PrivateNoLoopback）：
// 回环拒、私网放行、链路本地/云元数据恒拒。夹具面放行回环，故此断言直接用生产
// Policy 值、不经包级变量——防止有人把生产口径一并放宽。
func TestProductionPolicyPins(t *testing.T) {
	if err := egress.PrivateNoLoopback.Check("http://127.0.0.1:9090"); err == nil {
		t.Fatal("生产放行面应拒回环")
	}
	if err := egress.PrivateNoLoopback.Check("http://169.254.169.254/latest/meta-data/"); err == nil {
		t.Fatal("生产放行面应拒云元数据")
	}
	if err := egress.PrivateNoLoopback.Check("http://10.1.2.3:9090"); err != nil {
		t.Fatalf("生产放行面应放行私网（自建监控面在内网）: %v", err)
	}
}

// ConfiguredSources 纳入 n8n。
func TestConfiguredSourcesN8n(t *testing.T) {
	dir := t.TempDir()
	cfg := "datasources:\n  n8n:\n    url: http://n8n:5678\n    token: nk\n"
	if err := os.WriteFile(filepath.Join(dir, "ds.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BQ_DATASOURCES_CONFIG", filepath.Join(dir, "ds.yaml"))
	got := ConfiguredSources()
	if len(got) != 1 || got[0] != "n8n" {
		t.Fatalf("应只报 n8n: %v", got)
	}
}
