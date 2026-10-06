// http_query 只读外部系统查询工具（批次一百八十六消费轴）：凭证平面配置完的 HTTP
// 服务（泛型 http_api 或任何声明 base_url 字段的类型）立即可被对话使用——专家拿实例
// 名查 API，不再需要每系统一个专属 MCP server（datasources 六源硬编码的泛化面）。
// 安全面（代码钉死非提示词约定）：目标 URL 钉死凭证实例的 base_url（工具只能追加
// path，不能换 host=变不成开放代理）；GET-only；出站守卫由组合根注入（engine 不依赖
// netguard——policy 红线，守卫语义与凭证连通性测试同参）；响应体 ≤64KB 截断。
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
)

// HTTPQueryTarget 组合根注入的解析产物：BaseURL=凭证实例 base_url；Auth 按该实例
// 认证方式装配（bearer/basic/header；nil=匿名——非泛型类型的鉴权形态不由本工具代填）。
type HTTPQueryTarget struct {
	Label   string // 实例名（出参回显，对账用）
	BaseURL string
	Auth    func(*http.Request)
}

// Lookup 凭证实例 → 查询目标（组合根闭包：未注册/禁用/缺 base_url 字段=错误）。
type Lookup func(ctx context.Context, instance string) (HTTPQueryTarget, error)

// URLGuard 出站守卫缝（组合根注入 netguard.CheckURL；nil=不设防——仅测试装配）。
type URLGuard func(u string) error

// HTTPQueryArgs 入参（schema 自动推导进 LLM 工具面）。
type HTTPQueryArgs struct {
	Credential string            `json:"credential" jsonschema:"required,description=凭证实例名（凭证页已录入且启用，如 gitlab-prod）"`
	Path       string            `json:"path" jsonschema:"required,description=API 路径，必须以 / 开头（如 /api/v4/projects）"`
	Query      map[string]string `json:"query,omitempty" jsonschema:"description=可选查询参数键值对"`
}

// httpQueryResult 出参（JSON 信封；ok=2xx。非 2xx 也回 body 供专家判读 401/404 语义）。
type httpQueryResult struct {
	OK          bool   `json:"ok"`
	Credential  string `json:"credential,omitempty"`
	Status      int    `json:"status,omitempty"`
	LatencyMS   int64  `json:"latency_ms,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	Body        string `json:"body,omitempty"`
	Truncated   bool   `json:"truncated,omitempty"`
	Error       string `json:"error,omitempty"`
}

const (
	httpQueryTimeout   = 15 * time.Second
	httpQueryBodyLimit = 64 << 10
)

// NewHTTPQuery 构造 http_query 工具（eino InvokableTool，schema 自动推导）。
func NewHTTPQuery(lookup Lookup, guard URLGuard) (tool.InvokableTool, error) {
	return utils.InferTool("http_query",
		"用已配置的服务凭证做只读 HTTP GET 查询（目标钉死该凭证的 base_url，只能追加路径与查询参数）。适用于 GitLab/Grafana 等已在凭证页录入的服务实例；非 2xx 时照实返回状态码与响应体（401=凭证无效，404=路径不存在）。返回 JSON：{ok, status, latency_ms, content_type, body(≤64KB), truncated}。",
		func(ctx context.Context, args HTTPQueryArgs) (string, error) {
			return httpQueryRun(ctx, lookup, guard, args)
		})
}

func httpQueryRun(ctx context.Context, lookup Lookup, guard URLGuard, args HTTPQueryArgs) (string, error) {
	res := httpQueryResult{Credential: args.Credential}
	fail := func(format string, a ...any) (string, error) {
		res.Error = fmt.Sprintf(format, a...)
		b, _ := json.Marshal(res)
		return string(b), nil
	}
	if lookup == nil {
		return fail("http_query 未装配凭证解析（组合根缺装）")
	}
	path := strings.TrimSpace(args.Path)
	if path == "" || !strings.HasPrefix(path, "/") {
		return fail("path 必须以 / 开头（如 /api/v4/projects）")
	}
	t, err := lookup(ctx, strings.TrimSpace(args.Credential))
	if err != nil {
		return fail("%v", err)
	}
	if t.BaseURL == "" {
		return fail("凭证实例 %q 未解析出 base_url", t.Label)
	}
	u, perr := url.Parse(strings.TrimRight(t.BaseURL, "/") + path)
	if perr != nil {
		return fail("URL 拼装失败: %v", perr)
	}
	if len(args.Query) > 0 {
		q := u.Query()
		for k, v := range args.Query {
			q.Set(k, v)
		}
		u.RawQuery = q.Encode()
	}
	if guard != nil {
		if gerr := guard(u.String()); gerr != nil {
			return fail("目标被出站守卫拒绝: %v", gerr)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, httpQueryTimeout)
	defer cancel()
	req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if rerr != nil {
		return fail("请求构造失败: %v", rerr)
	}
	req.Header.Set("Accept", "application/json")
	if t.Auth != nil {
		t.Auth(req)
	}
	start := time.Now()
	resp, derr := (&http.Client{
		Timeout: httpQueryTimeout,
		// 不跟随重定向：跟随会把钉死的 host 悄悄换掉（开放代理面）+ SSRF 守卫被绕过。
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}).Do(req)
	res.LatencyMS = time.Since(start).Milliseconds()
	if derr != nil {
		return fail("请求失败: %v", derr)
	}
	defer func() { _ = resp.Body.Close() }()
	res.Status = resp.StatusCode
	res.ContentType = resp.Header.Get("Content-Type")
	body, _ := io.ReadAll(io.LimitReader(resp.Body, httpQueryBodyLimit+1))
	if len(body) > httpQueryBodyLimit {
		body = body[:httpQueryBodyLimit]
		res.Truncated = true
	}
	res.Body = string(body)
	res.OK = resp.StatusCode >= 200 && resp.StatusCode < 300
	b, _ := json.Marshal(res)
	return string(b), nil
}
