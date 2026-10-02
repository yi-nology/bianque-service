// Package kbx 是 knowledge-base MCP server（retrieve / health 两工具，RAGFlow
// HTTP 客户端）。
//
// 错误形态钉点：retrieve 的三类业务错误以 isError=true 的 content[0].text 返回：
// handler 返回 mcp.NewToolResultError(<消息原文>)，原文逐字：
//   - "KB_API_KEY 未配置（环境变量 KB_API_KEY 必需）"
//   - "RAG 服务返回错误: code=%s msg=%s"
//   - "RAG 服务调用失败: %v"（网络错/超时/HTTP>=400）
//
// env 读取时机：进程启动快照——包级 var cfg 在 main import 本包时经 loadConfig()
// 读一次，retrieve 的鉴权头、health 的 kb_api_key_set 消费同一快照。
//
// 实现口径（记录在案）：
//   - 网络错内层文案为 Go net/http 形态（"Post \"...\": dial tcp ..."，外壳逐字
//     一致，内层文案属语言层差异）；
//   - HTTP >= 400 主动构造文案 "HTTP Error %d: %s"（http.StatusText）；
//   - 响应体非 JSON：不包外壳原样返回（解析错文案属语言层差异）；
//   - top_k 非整数入参：GetInt 回退缺省 8（与 terminalx timeout 同款口径）；
//   - content 截断按 []rune 码点切片（字节切片会切碎多字节字符）；
//   - schema：top_k integer vs number（mcp-go 无 integer 档）；
//   - uptime_seconds：math.Round 半远离零；整值浮点序列化为 "5" 形态。

package kbx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
)

// ---- 配置快照----

// config 配置快照：baseURL/apiKey 源自环境变量，datasetIDs 固化在代码
// （运维案例数据集，不设环境变量），startTime 供 health 的 uptime_seconds。
type config struct {
	baseURL    string
	apiKey     string
	datasetIDs []string
	startTime  time.Time
}

// defaultBaseURL KB_BASE_URL 缺省。
const defaultBaseURL = "http://43.138.82.5:80"

// httpc RAGFlow 客户端：60s 总超时。
var httpc = &http.Client{Timeout: 60 * time.Second}

// newConfig 读一次环境变量。
func newConfig() config {
	raw, ok := os.LookupEnv("KB_BASE_URL")
	if !ok {
		raw = defaultBaseURL
	}
	return config{
		baseURL:    strings.TrimRight(raw, "/"),
		apiKey:     os.Getenv("KB_API_KEY"),
		datasetIDs: []string{"6275de4c811011f1bf7b73f5dd68c055"},
		startTime:  time.Now(),
	}
}

// cfg 进程启动快照。
var cfg = newConfig()

// ---- 语义辅助（falsy 链 / str 形态 / 缺键缺省）----

// truthy 真值语义：
// None/false/0/0.0/"" 为假，其余为真。
func truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case string:
		return t != ""
	case float64:
		return t != 0
	default:
		return true
	}
}

// strOf 字符串化（错误串 %s 形态）：None→"None"、True/False、字符串原样、
// 其余 fmt %v。
func strOf(v any) string {
	switch t := v.(type) {
	case nil:
		return "None"
	case bool:
		if t {
			return "True"
		}
		return "False"
	case string:
		return t
	default:
		return fmt.Sprintf("%v", t)
	}
}

// getOrDefault 缺键回落 default：仅键缺失回落 default（显式 null → nil，
// 不回落——与 Go 直接下标取值的零值语义不同）。
func getOrDefault(m map[string]any, key string, def any) any {
	if v, ok := m[key]; ok {
		return v
	}
	return def
}

// strOrEmpty 真值字符串原样，falsy
// （含 None/空串/false/0）回空串。真值非字符串
// 属协议外输入，Go 回空串。
func strOrEmpty(v any) string {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return ""
}

// codeIsZero 数值归零判读：False/0/0.0 均视作 0，None/字符串/缺键 ≠ 0。
func codeIsZero(v any) bool {
	switch t := v.(type) {
	case bool:
		return !t
	case float64:
		return t == 0
	default:
		return false
	}
}

// truncateRunes 按码点截断（字节切片会碎多字节字符）。
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// ---- RAGFlow 客户端----

// postJSON POST JSON 到 RAGFlow API，返回解析后的整体响应；网络错/超时/HTTP>=400
// 一律 "RAG 服务调用失败: %v" 外壳。
// 响应体非 JSON 不包外壳原样返回。
func postJSON(path string, payload any) (map[string]any, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("RAG 服务调用失败: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, cfg.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("RAG 服务调用失败: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+cfg.apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("RAG 服务调用失败: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("RAG 服务调用失败: HTTP Error %d: %s",
			resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("RAG 服务调用失败: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ---- retrieve----

// match 命中分块。
type match struct {
	ChunkID   any    `json:"chunk_id"`
	Content   string `json:"content"`
	DatasetID any    `json:"dataset_id"`
	Score     any    `json:"score"`
}

// retrieveResult 返回形态 {"query","matches"}（matches 恒非 nil → JSON []）。
type retrieveResult struct {
	Query   string  `json:"query"`
	Matches []match `json:"matches"`
}

// retrieveBody 请求体。
type retrieveBody struct {
	Question   string   `json:"question"`
	DatasetIDs []string `json:"dataset_ids"`
	TopK       int      `json:"top_k"`
}

// clampTopK max(1, min(int(top_k), 20))（int() 由 handler 的 GetInt
// 承担；非法入参行为差异见包注释）。
func clampTopK(n int) int { return max(1, min(n, 20)) }

// retrieve 检索知识库文档分块。顺序钉点：空 query 检查 →
// KB_API_KEY 检查 → POST。错误经 error 返回，
// handler 转 NewToolResultError。
func retrieve(query string, topK int) (any, error) {
	q := strings.TrimSpace(query)
	if query == "" || q == "" {
		// 契约 `{"query": query or "", "matches": []}`：空串回 ""，
		// 纯空白回原文（非 strip 后形态）。
		return retrieveResult{Query: query, Matches: []match{}}, nil
	}
	if cfg.apiKey == "" {
		return nil, errors.New("KB_API_KEY 未配置（环境变量 KB_API_KEY 必需）")
	}
	data, err := postJSON("/api/v1/retrieval", retrieveBody{
		Question:   q,
		DatasetIDs: cfg.datasetIDs,
		TopK:       clampTopK(topK),
	})
	if err != nil {
		return nil, err
	}
	if !codeIsZero(data["code"]) {
		return nil, fmt.Errorf("RAG 服务返回错误: code=%s msg=%s",
			strOf(data["code"]), strOf(data["message"]))
	}
	// chunks = (data.get("data") or {}).get("chunks") or []
	var chunks []any
	if d, ok := data["data"].(map[string]any); ok {
		chunks, _ = d["chunks"].([]any)
	}
	matches := make([]match, 0, len(chunks))
	for _, c := range chunks {
		cm, ok := c.(map[string]any)
		if !ok {
			continue // 非成员条目跳过
		}
		matches = append(matches, match{
			ChunkID:   getOrDefault(cm, "id", ""),
			Content:   truncateRunes(strOrEmpty(cm["content"]), 1500),
			DatasetID: getOrDefault(cm, "dataset_id", ""),
			// score or similarity or 0：falsy 语义——0.0 同样回退 similarity。
			Score: pyScore(cm),
		})
	}
	return retrieveResult{Query: q, Matches: matches}, nil
}

// pyScore common.py:91 `c.get("score") or c.get("similarity") or 0` 等价：
// score 真值取 score，否则 similarity 真值取 similarity，否则 0（int）。
func pyScore(cm map[string]any) any {
	if truthy(cm["score"]) {
		return cm["score"]
	}
	if truthy(cm["similarity"]) {
		return cm["similarity"]
	}
	return 0
}

// ---- health：纯内存，恒成功，不发网络 ----

// healthResult 字段序固定。
type healthResult struct {
	Status        string   `json:"status"`
	Mode          string   `json:"mode"`
	BaseURL       string   `json:"base_url"`
	DatasetIDs    []string `json:"dataset_ids"`
	KBAPIKeySet   bool     `json:"kb_api_key_set"`
	UptimeSeconds float64  `json:"uptime_seconds"`
}

func health() healthResult {
	return healthResult{
		Status:        "ok",
		Mode:          "rag",
		BaseURL:       cfg.baseURL,
		DatasetIDs:    append([]string(nil), cfg.datasetIDs...),
		KBAPIKeySet:   cfg.apiKey != "",
		UptimeSeconds: math.Round(time.Since(cfg.startTime).Seconds()*1000) / 1000,
	}
}

// ---- 工具注册----

// Register 注册 knowledge-base 的两工具。
func Register(r *serverkit.Registrar) {
	r.Add(mcp.NewTool("retrieve",
		serverkit.ReadOnly(),
		mcp.WithDescription(`检索知识库文档分块（RAGFlow /api/v1/retrieval，chunk 级证据）。返回 {query, matches[]}；
matches[].content 为命中文档分块，供蒸馏引用；检索数据集固化在代码（运维案例数据集）。`),
		mcp.WithString("query", mcp.Required()),
		mcp.WithNumber("top_k", mcp.DefaultNumber(8)),
	), retrieveHandler())

	r.Add(mcp.NewTool("health",
		serverkit.ReadOnly(),
		mcp.WithDescription(`查询知识库服务状态（base_url/dataset_ids/API key 是否已配置）。`),
	), healthHandler())
}

// retrieveHandler retrieve：query 必填；业务错误（无 key / code!=0 / 网络错）→ NewToolResultError
// 。
func retrieveHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		query, err := req.RequireString("query")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		topK := req.GetInt("top_k", 8)
		payload, err := retrieve(query, topK)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return mcp.NewToolResultText(result.Marshal(payload)), nil
	}
}

// healthHandler health：无入参、纯内存、恒成功。
func healthHandler() server.ToolHandlerFunc {
	return func(_ context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultText(result.Marshal(health())), nil
	}
}
