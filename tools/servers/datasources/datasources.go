// Package datasources 提供「声明式数据源」MCP server（A5，spec
// 2026-09-14-aiops-uplift-design §5；批次九十扩五源；n8n 源随 n8n-ops 包批次加入）：
// Prometheus / Alertmanager / 夜莺 / Loki / Elasticsearch / n8n 六类只读查询源。
//
// 数据源经 YAML 声明（url + 可选 headers），路径取 env BQ_DATASOURCES_CONFIG；缺文件
// = 零数据源（工具调用时如实报「未配置」，server 本身可正常起——挂载即治理，配没配
// 数据是实例的事）。全部工具只读 GET（ES 走 URI search，不收 body），结果 JSON 原样
// 透传（大输出的预算/落盘由消费方 runner 装饰器统一治理）。stdout 纯净铁律同全仓。
package datasources

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"git.enjoye.top/enjoydream/bianque/internal/egress"
	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/oekit/pkg/pagination"
)

// Source 单个数据源声明。
type Source struct {
	URL     string            `yaml:"url"`
	Headers map[string]string `yaml:"headers"`
	// Token 简便形态（等价 headers.Authorization: Bearer <token>；夜莺/Loki/ES 用）。
	Token string `yaml:"token"`
}

type config struct {
	Datasources struct {
		Prometheus   *Source `yaml:"prometheus"`
		Alertmanager *Source `yaml:"alertmanager"`
		Nightingale  *Source `yaml:"nightingale"`
		Loki         *Source `yaml:"loki"`
		Elastic      *Source `yaml:"elastic"`
		N8n          *Source `yaml:"n8n"`
	} `yaml:"datasources"`
}

// policy 本面的放行面（URL 面策略单源）。
//
// 写面校验与拨号层守卫都从**这一个** Policy 值派生——口径一致不靠「记得两边填
// 一样」（与 internal/egress 的同一条纪律）。测试夹具把它换成
// egress.TestFixture()（放行回环，让 httptest 假上游可达；守卫其余部分仍在）。
var policy = egress.PrivateNoLoopback

// httpClient 出站客户端（带拨号层守卫）。
//
// 守卫口径 = egress.PrivateNoLoopback：自建监控面（Prometheus/Loki/ES 都在内网，
// 私网放行是本能力目的），但**回环拒**（平台自己与旁路容器跑在回环段）；
// 链路本地/云元数据（169.254.169.254）由上游 netguard **恒拒**，与放行位无关。
//
// 为什么必须有：数据源 URL 出自**用户可建的 datasources 凭证** ⇒ 平台级 server
// 成了任意用户选定的出网代理（2026-10-23 安全评测 P1）。
var httpClient = policy.MustClient(&http.Client{Timeout: 30 * time.Second})

// loadConfig 读数据源声明；缺文件返回空配置（零数据源合法）。
func loadConfig() (*config, error) {
	path := os.Getenv("BQ_DATASOURCES_CONFIG")
	cfg := &config{}
	if path == "" {
		return cfg, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return nil, err
	}
	if err := yaml.Unmarshal(raw, cfg); err != nil {
		return nil, fmt.Errorf("数据源配置解析失败: %w", err)
	}
	return cfg, nil
}

func queryEscape(s string) string { return url.QueryEscape(s) }

// getJSON 只读 GET → JSON 文本透传（非 2xx 报错信封）。
func getJSON(ctx context.Context, src *Source, path string) string {
	if src == nil || src.URL == "" {
		return result.Marshal(map[string]string{"error": "数据源未配置（BQ_DATASOURCES_CONFIG）"})
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, trimSlash(src.URL)+path, nil)
	if err != nil {
		return result.Marshal(map[string]string{"error": err.Error()})
	}
	// 写面校验（与拨号层同源同一个 Policy）：URL 出自用户可写的凭证字段 ⇒ 必过。
	if gerr := policy.Check(req.URL.String()); gerr != nil {
		return result.Marshal(map[string]string{"error": "数据源地址被出站守卫拒绝: " + gerr.Error()})
	}
	for k, v := range src.Headers {
		req.Header.Set(k, v)
	}
	if src.Token != "" {
		req.Header.Set("Authorization", "Bearer "+src.Token)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return result.Marshal(map[string]string{"error": err.Error()})
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return result.Marshal(map[string]string{"error": err.Error()})
	}
	if resp.StatusCode/100 != 2 {
		return result.Marshal(map[string]string{"error": fmt.Sprintf("上游 %d: %.300s", resp.StatusCode, string(body))})
	}
	return string(body)
}

func trimSlash(u string) string {
	for len(u) > 0 && u[len(u)-1] == '/' {
		u = u[:len(u)-1]
	}
	return u
}

// Register 注册 10 个只读查询工具（未配置的数据源调用时如实报「未配置」——工具面稳定，
// 配置态决定可用性；manifest 工具数与治理黄金表同步，改这里须同步 manifest_test）。
func Register(r *serverkit.Registrar) {
	r.Add(mcp.NewTool("prom_query",
		serverkit.ReadOnly(),
		mcp.WithDescription("Run an instant PromQL query against the configured Prometheus (read-only). Args: expr - PromQL expression; time - optional RFC3339/rfc3339Nano evaluation timestamp."),
		mcp.WithString("expr", mcp.Required(), mcp.Description("PromQL expression, e.g. node_load1 > 4")),
		mcp.WithString("time", mcp.Description("optional evaluation time (RFC3339)")),
	), makePromHandler())

	r.Add(mcp.NewTool("am_alerts",
		serverkit.ReadOnly(),
		mcp.WithDescription("List currently firing/resolved alerts from the configured Alertmanager v2 API (read-only)."),
	), makeAMHandler())

	r.Add(mcp.NewTool("nms_alerts",
		serverkit.ReadOnly(),
		mcp.WithDescription("List recent alerts from the configured Nightingale (n9e) instance (read-only). Args: status - optional: firing|resolved|all (default firing)."),
		mcp.WithString("status", mcp.Description("firing|resolved|all (default firing)")),
	), makeNMSHandler())

	r.Add(mcp.NewTool("loki_query_range",
		serverkit.ReadOnly(),
		mcp.WithDescription("Query a range of logs from the configured Loki with LogQL (read-only). Args: query - LogQL expression (required); limit - optional max entries (default 100); since - optional lookback like 30m/2h (default 1h)."),
		mcp.WithString("query", mcp.Required(), mcp.Description(`LogQL expression, e.g. {job="varlogs"} |= "OOMKill"`)),
		mcp.WithNumber("limit", mcp.Description("max entries (default 100)")),
		mcp.WithString("since", mcp.Description("lookback window, e.g. 30m/2h (default 1h)")),
	), makeLokiHandler())

	r.Add(mcp.NewTool("loki_labels",
		serverkit.ReadOnly(),
		mcp.WithDescription("List label names from the configured Loki (read-only). Useful before loki_query_range to discover selectable labels."),
	), makeLokiLabelsHandler())

	r.Add(mcp.NewTool("es_search",
		serverkit.ReadOnly(),
		mcp.WithDescription("Run a read-only URI search against the configured Elasticsearch (GET _search, no request body). Args: q - Lucene query string (required); index - optional index or pattern (default _all); size - optional hits size 1-100 (default 50); sort - optional e.g. @timestamp:desc."),
		mcp.WithString("q", mcp.Required(), mcp.Description("Lucene query string, e.g. status:500 AND service:gateway")),
		mcp.WithString("index", mcp.Description("index or pattern (default _all)")),
		mcp.WithNumber("size", mcp.Description("hits size 1-100 (default 50)")),
		mcp.WithString("sort", mcp.Description("sort expression, e.g. @timestamp:desc")),
	), makeESHandler())

	r.Add(mcp.NewTool("n8n_list_workflows",
		serverkit.ReadOnly(),
		mcp.WithDescription("List workflows from the configured n8n public API (read-only). Args: limit - optional max entries 1-100 (default 50); tag - optional filter by tag name."),
		mcp.WithNumber("limit", mcp.Description("max entries 1-100 (default 50)")),
		mcp.WithString("tag", mcp.Description("filter by tag name")),
	), makeN8nWorkflowsHandler())

	r.Add(mcp.NewTool("n8n_get_workflow",
		serverkit.ReadOnly(),
		mcp.WithDescription("Fetch one workflow (definition incl. active flag and nodes) from the configured n8n public API (read-only). Args: id - workflow id (required)."),
		mcp.WithString("id", mcp.Required(), mcp.Description("workflow id")),
	), makeN8nWorkflowHandler())

	r.Add(mcp.NewTool("n8n_list_executions",
		serverkit.ReadOnly(),
		mcp.WithDescription("List workflow executions from the configured n8n public API (read-only). Args: status - optional error|success|running|waiting; workflow_id - optional filter; limit - optional 1-100 (default 20)."),
		mcp.WithString("status", mcp.Description("error|success|running|waiting")),
		mcp.WithString("workflow_id", mcp.Description("filter by workflow id")),
		mcp.WithNumber("limit", mcp.Description("max entries 1-100 (default 20)")),
	), makeN8nExecutionsHandler())

	r.Add(mcp.NewTool("n8n_get_execution",
		serverkit.ReadOnly(),
		mcp.WithDescription("Fetch one execution (status, per-node error/details) from the configured n8n public API (read-only). Args: id - execution id (required)."),
		mcp.WithString("id", mcp.Required(), mcp.Description("execution id")),
	), makeN8nExecutionHandler())
}

// make*Handler handler 构造器（与注册解耦，测试直调）。
func makePromHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		expr, err := req.RequireString("expr")
		if err != nil {
			return serverkit.Structured(map[string]string{"error": err.Error()}), nil
		}
		cfg, err := loadConfig()
		if err != nil {
			return serverkit.Structured(map[string]string{"error": err.Error()}), nil
		}
		q := "?query=" + queryEscape(expr)
		if tm := req.GetString("time", ""); tm != "" {
			q += "&time=" + queryEscape(tm)
		}
		return serverkit.StructuredRawResult(getJSON(ctx, cfg.Datasources.Prometheus, "/api/v1/query"+q)), nil
	}
}

func makeAMHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		cfg, err := loadConfig()
		if err != nil {
			return serverkit.Structured(map[string]string{"error": err.Error()}), nil
		}
		return serverkit.StructuredRawResult(getJSON(ctx, cfg.Datasources.Alertmanager, "/api/v2/alerts")), nil
	}
}

func makeNMSHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		status := req.GetString("status", "firing")
		if status == "" {
			status = "firing"
		}
		cfg, err := loadConfig()
		if err != nil {
			return serverkit.Structured(map[string]string{"error": err.Error()}), nil
		}
		return serverkit.StructuredRawResult(getJSON(ctx, cfg.Datasources.Nightingale, "/api/n9e/v1/alert-cur-events?status="+queryEscape(status))), nil
	}
}

// makeLokiHandler query_range：since 缺省/非法回退 1h；start/end 纳秒时间戳（Loki API 语义）。
func makeLokiHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		query, err := req.RequireString("query")
		if err != nil {
			return serverkit.Structured(map[string]string{"error": err.Error()}), nil
		}
		cfg, err := loadConfig()
		if err != nil {
			return serverkit.Structured(map[string]string{"error": err.Error()}), nil
		}
		d := time.Hour
		if s := strings.TrimSpace(req.GetString("since", "")); s != "" {
			if parsed, perr := time.ParseDuration(s); perr == nil && parsed > 0 {
				d = parsed
			}
		}
		now := time.Now()
		q := fmt.Sprintf("?query=%s&limit=%d&start=%d&end=%d",
			queryEscape(query), clampLimit(req.GetInt("limit", 100), 1000, 100),
			now.Add(-d).UnixNano(), now.UnixNano())
		return serverkit.StructuredRawResult(getJSON(ctx, cfg.Datasources.Loki, "/loki/api/v1/query_range"+q)), nil
	}
}

func makeLokiLabelsHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		cfg, err := loadConfig()
		if err != nil {
			return serverkit.Structured(map[string]string{"error": err.Error()}), nil
		}
		return serverkit.StructuredRawResult(getJSON(ctx, cfg.Datasources.Loki, "/loki/api/v1/labels")), nil
	}
}

// makeESHandler URI search：GET 无 body（不破全 server 只读 GET 铁律）；index 消毒
// （剔 ..、trim 斜杠，空回 _all）。复杂聚合场景留给专用链路，本工具定位 triage。
func makeESHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		q, err := req.RequireString("q")
		if err != nil {
			return serverkit.Structured(map[string]string{"error": err.Error()}), nil
		}
		cfg, err := loadConfig()
		if err != nil {
			return serverkit.Structured(map[string]string{"error": err.Error()}), nil
		}
		index := strings.Trim(strings.ReplaceAll(strings.TrimSpace(req.GetString("index", "")), "..", ""), "/")
		if index == "" {
			index = "_all"
		}
		path := fmt.Sprintf("/%s/_search?q=%s&size=%d", index, queryEscape(q), clampLimit(req.GetInt("size", 50), 100, 50))
		if sort := strings.TrimSpace(req.GetString("sort", "")); sort != "" {
			path += "&sort=" + queryEscape(sort)
		}
		return serverkit.StructuredRawResult(getJSON(ctx, cfg.Datasources.Elastic, path)), nil
	}
}

// clampLimit 工具侧数值钳制（结果体另有 4MB 读取上限兜底；超限回退不是报错——LLM 传参
// 宽容语义同 ask-ops timeout 数字宽容）。
//
// 口径（默认条数 / 上限 / 超限钳到上限）改由 oekit pagination.Policy 统一表达，
// 各数据源只声明自己的两个数字，不再各写一份钳位逻辑。
func clampLimit(n, max, def int) int {
	policy := pagination.Policy{
		DefaultPageSize: def,
		MaxPageSize:     max,
		OverMax:         pagination.OverMaxClamp,
	}
	return policy.NormalizeLimit(n)
}

// ── n8n 源（公共 API /api/v1，认证 X-N8N-API-KEY 头：声明侧仍用 token 字段承载，
// handler 侧映射为头——配置面六源统一 url+token 形态，n8n 特有契约留在工具实现）──

// n8nSource 取已声明的 n8n 源并把 token 映射成 API key 头（每次调用浅拷贝，不污染
// 配置对象；token 为空=配置里没填 key，交给 getJSON 原样发匿名请求由上游 401 定性）。
func n8nSource(cfg *config) *Source {
	src := cfg.Datasources.N8n
	if src == nil || src.URL == "" {
		return nil
	}
	if src.Token == "" {
		return src
	}
	clone := *src
	clone.Token = "" // token 已映射为 API key 头，清掉防 getJSON 再发一份 Bearer
	clone.Headers = map[string]string{}
	for k, v := range src.Headers { // 显式 headers 优先于 token 映射
		clone.Headers[k] = v
	}
	if _, dup := clone.Headers["X-N8N-API-KEY"]; !dup {
		clone.Headers["X-N8N-API-KEY"] = src.Token
	}
	return &clone
}

// pathID 路径段消毒（同 ES index 口径：剔 ..、trim 斜杠）。
func pathID(s string) string {
	return strings.Trim(strings.ReplaceAll(strings.TrimSpace(s), "..", ""), "/")
}

func makeN8nWorkflowsHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		cfg, err := loadConfig()
		if err != nil {
			return serverkit.Structured(map[string]string{"error": err.Error()}), nil
		}
		q := fmt.Sprintf("?limit=%d", clampLimit(req.GetInt("limit", 50), 100, 50))
		if tag := strings.TrimSpace(req.GetString("tag", "")); tag != "" {
			q += "&tag=" + queryEscape(tag)
		}
		return serverkit.StructuredRawResult(getJSON(ctx, n8nSource(cfg), "/api/v1/workflows"+q)), nil
	}
}

func makeN8nWorkflowHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, err := req.RequireString("id")
		if err != nil {
			return serverkit.Structured(map[string]string{"error": err.Error()}), nil
		}
		cfg, err := loadConfig()
		if err != nil {
			return serverkit.Structured(map[string]string{"error": err.Error()}), nil
		}
		return serverkit.StructuredRawResult(getJSON(ctx, n8nSource(cfg), "/api/v1/workflows/"+pathID(id))), nil
	}
}

func makeN8nExecutionsHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		cfg, err := loadConfig()
		if err != nil {
			return serverkit.Structured(map[string]string{"error": err.Error()}), nil
		}
		q := fmt.Sprintf("?limit=%d", clampLimit(req.GetInt("limit", 20), 100, 20))
		if st := strings.TrimSpace(req.GetString("status", "")); st != "" {
			q += "&status=" + queryEscape(st)
		}
		if wid := strings.TrimSpace(req.GetString("workflow_id", "")); wid != "" {
			q += "&workflowId=" + queryEscape(wid)
		}
		return serverkit.StructuredRawResult(getJSON(ctx, n8nSource(cfg), "/api/v1/executions"+q)), nil
	}
}

func makeN8nExecutionHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, err := req.RequireString("id")
		if err != nil {
			return serverkit.Structured(map[string]string{"error": err.Error()}), nil
		}
		cfg, err := loadConfig()
		if err != nil {
			return serverkit.Structured(map[string]string{"error": err.Error()}), nil
		}
		return serverkit.StructuredRawResult(getJSON(ctx, n8nSource(cfg), "/api/v1/executions/"+pathID(id))), nil
	}
}

// ConfiguredSources 返回已配置源名（health 自检 detail 用；未配置合法，加载失败返回 nil）。
func ConfiguredSources() []string {
	cfg, err := loadConfig()
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range []struct {
		name string
		src  *Source
	}{
		{"prometheus", cfg.Datasources.Prometheus},
		{"alertmanager", cfg.Datasources.Alertmanager},
		{"nightingale", cfg.Datasources.Nightingale},
		{"loki", cfg.Datasources.Loki},
		{"elastic", cfg.Datasources.Elastic},
		{"n8n", cfg.Datasources.N8n},
	} {
		if e.src != nil && e.src.URL != "" {
			out = append(out, e.name)
		}
	}
	return out
}
