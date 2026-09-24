// Package datasources 提供「声明式数据源」MCP server（A5，spec
// 2026-09-14-aiops-uplift-design §5）：Prometheus / Alertmanager / 夜莺 三类只读查询源。
//
// 数据源经 YAML 声明（url + 可选 headers），路径取 env BQ_DATASOURCES_CONFIG；缺文件
// = 零数据源（工具调用时如实报「未配置」，server 本身可正常起——挂载即治理，配没配
// 数据是实例的事）。全部工具只读 GET，结果 JSON 原样透传（大输出的预算/落盘由消费方
// runner 装饰器统一治理）。stdout 纯净铁律同全仓。
package datasources

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"

	"gopkg.in/yaml.v3"

	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// Source 单个数据源声明。
type Source struct {
	URL     string            `yaml:"url"`
	Headers map[string]string `yaml:"headers"`
	// Token 夜莺专用简便形态（等价 headers.Authorization: Bearer <token>）。
	Token string `yaml:"token"`
}

type config struct {
	Datasources struct {
		Prometheus   *Source `yaml:"prometheus"`
		Alertmanager *Source `yaml:"alertmanager"`
		Nightingale  *Source `yaml:"nightingale"`
	} `yaml:"datasources"`
}

var httpClient = &http.Client{Timeout: 30 * time.Second}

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

// Register 注册 3 个只读查询工具（未配置的数据源调用时如实报「未配置」——工具面稳定，
// 配置态决定可用性；manifest 工具数恒 3 便于治理黄金表）。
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
}

// make*Handler handler 构造器（与注册解耦，测试直调）。
func makePromHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		expr, err := req.RequireString("expr")
		if err != nil {
			return mcp.NewToolResultText(result.Marshal(map[string]string{"error": err.Error()})), nil
		}
		cfg, err := loadConfig()
		if err != nil {
			return mcp.NewToolResultText(result.Marshal(map[string]string{"error": err.Error()})), nil
		}
		q := "?query=" + queryEscape(expr)
		if tm := req.GetString("time", ""); tm != "" {
			q += "&time=" + queryEscape(tm)
		}
		return mcp.NewToolResultText(getJSON(ctx, cfg.Datasources.Prometheus, "/api/v1/query"+q)), nil
	}
}

func makeAMHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		cfg, err := loadConfig()
		if err != nil {
			return mcp.NewToolResultText(result.Marshal(map[string]string{"error": err.Error()})), nil
		}
		return mcp.NewToolResultText(getJSON(ctx, cfg.Datasources.Alertmanager, "/api/v2/alerts")), nil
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
			return mcp.NewToolResultText(result.Marshal(map[string]string{"error": err.Error()})), nil
		}
		return mcp.NewToolResultText(getJSON(ctx, cfg.Datasources.Nightingale, "/api/n9e/v1/alert-cur-events?status="+queryEscape(status))), nil
	}
}
