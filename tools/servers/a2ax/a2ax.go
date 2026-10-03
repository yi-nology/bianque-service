// Package a2ax A2A 出向适配器（专家调度设计 2026-09-24 阶段三）：把外部 A2A agent
// 桥接为 bianque 工具面——专家 prompt 携带绑定的 agent 端点，LLM 经 a2a_task_send
// 委派任务、经 a2a_agent_card 自检对端能力。分层定位：MCP 管 Agent↔工具，A2A 管
// Agent↔Agent（Linux 基金会 AAIF，v0.3 card 路径 .well-known/agent-card.json）。
// 只实现非流式最小闭环（card + message/send）；流式/推送待真需求另立。
package a2ax

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/bianque/tools/serverkit"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

const httpTimeout = 60 * time.Second

// Register 注册两件工具（catalog 组合根消费）。
func Register(r *serverkit.Registrar) {
	r.Add(mcp.NewTool("a2a_agent_card",
		serverkit.ReadOnly(),
		mcp.WithDescription(`Fetch an A2A agent card (capability self-description) from a remote agent.
Returns name/description/skills/endpoint. Use for capability discovery before delegating.
Args: url - agent base URL (card fetched from <url>/.well-known/agent-card.json)`),
		mcp.WithString("url", mcp.Required(), mcp.Description("remote agent base URL")),
	), cardHandler())

	r.Add(mcp.NewTool("a2a_task_send",
		mcp.WithDescription(`Delegate a task to a remote A2A agent (JSON-RPC message/send, non-streaming).
Returns the task state and any text parts produced. Read-only side effects are the remote
agent's responsibility — bianque audits the delegation itself.
Args:
  url     - remote agent base URL (card fetched first to resolve the endpoint)
  message - task text for the remote agent`),
		mcp.WithString("url", mcp.Required(), mcp.Description("remote agent base URL")),
		mcp.WithString("message", mcp.Required(), mcp.Description("task text")),
	), taskHandler())
}

// agentCard A2A agent card 的最小消费面（v0.3 字段子集）。
type agentCard struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	URL         string `json:"url"`
	Version     string `json:"version"`
	// Skills 技能清单（id/name/description/tags）原样下发，不做结构化收窄。
	Skills []map[string]any `json:"skills"`
}

func fetchCard(ctx context.Context, base string) (*agentCard, error) {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" || (!strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://")) {
		return nil, fmt.Errorf("url 必须为 http(s) 地址")
	}
	client := &http.Client{Timeout: httpTimeout}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/.well-known/agent-card.json", nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("agent card 拉取失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		// v0.2 兼容：旧路径 agent.json
		req2, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/.well-known/agent.json", nil)
		if resp2, err2 := client.Do(req2); err2 == nil {
			defer func() { _ = resp2.Body.Close() }()
			if resp2.StatusCode == http.StatusOK {
				var c agentCard
				if err := json.NewDecoder(resp2.Body).Decode(&c); err == nil {
					if c.URL == "" {
						c.URL = base
					}
					return &c, nil
				}
			}
		}
		return nil, fmt.Errorf("agent card 拉取失败: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var c agentCard
	if err := json.Unmarshal(body, &c); err != nil {
		return nil, fmt.Errorf("agent card 解析失败: %w", err)
	}
	if c.URL == "" {
		c.URL = base
	}
	return &c, nil
}

// taskResult message/send 结果的最小消费面：状态 + 全部文本 parts。
type taskResult struct {
	ID    string `json:"id"`
	State string `json:"state"`
	Text  string `json:"text"`
	Raw   string `json:"raw"`
}

func sendTask(ctx context.Context, base, message string) (*taskResult, error) {
	card, err := fetchCard(ctx, base)
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimRight(card.URL, "/")
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		return nil, fmt.Errorf("agent card url 非法: %q", card.URL)
	}
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      time.Now().UnixMilli(),
		"method":  "message/send",
		"params": map[string]any{
			"message": map[string]any{
				"role":      "user",
				"kind":      "message",
				"messageId": fmt.Sprintf("bianque-%d", time.Now().UnixNano()),
				"parts":     []map[string]any{{"kind": "text", "text": message}},
			},
		},
	}
	body, _ := json.Marshal(payload)
	client := &http.Client{Timeout: httpTimeout}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("A2A 委派失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var rpc struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &rpc); err != nil {
		return nil, fmt.Errorf("A2A 响应非 JSON-RPC: %s", truncate(string(raw), 200))
	}
	if rpc.Error != nil {
		return nil, fmt.Errorf("A2A 对端错误: %s", rpc.Error.Message)
	}
	out := &taskResult{Raw: truncate(string(rpc.Result), 4000)}
	// 从 result 提取任务状态与文本 parts（task.history[*].parts + artifacts.parts）。
	var res struct {
		ID     string `json:"id"`
		Status *struct {
			State string `json:"state"`
		} `json:"status"`
		History []struct {
			Parts []struct {
				Kind string `json:"kind"`
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"history"`
		Artifacts []struct {
			Parts []struct {
				Kind string `json:"kind"`
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"artifacts"`
	}
	if err := json.Unmarshal(rpc.Result, &res); err == nil {
		out.ID = res.ID
		if res.Status != nil {
			out.State = res.Status.State
		}
		var texts []string
		for _, h := range res.History {
			for _, p := range h.Parts {
				if p.Kind == "text" && strings.TrimSpace(p.Text) != "" {
					texts = append(texts, p.Text)
				}
			}
		}
		for _, a := range res.Artifacts {
			for _, p := range a.Parts {
				if p.Kind == "text" && strings.TrimSpace(p.Text) != "" {
					texts = append(texts, p.Text)
				}
			}
		}
		out.Text = truncate(strings.Join(texts, "\n"), 4000)
	}
	return out, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…（截断）"
}

func cardHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		url, err := req.RequireString("url")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		card, err := fetchCard(ctx, url)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		out, _ := json.MarshalIndent(card, "", "  ")
		return serverkit.StructuredRawResult(string(out)), nil
	}
}

func taskHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		url, err := req.RequireString("url")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		msg, err := req.RequireString("message")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		res, err := sendTask(ctx, url, msg)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		out, _ := json.MarshalIndent(res, "", "  ")
		return serverkit.StructuredRawResult(string(out)), nil
	}
}
