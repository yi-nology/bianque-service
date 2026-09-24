// Package kbx 是 knowledge-base MCP server 的 Go 移植（retrieve / health 两工具，
// RAGFlow HTTP 客户端；真相源 knowledge-base/common.py 全文 105 行 + tools.py 17 行）。
//
// 错误形态钉点：Python 端 retrieve 的三类 RuntimeError 经 FastMCP 转成
// isError=true 的 content[0].text（实测前缀 "Error executing tool retrieve: "，
// 属 FastMCP 包装层，见对拍 NOTES 已知偏差）；Go 等价 = handler 返回
// mcp.NewToolResultError(<消息原文>)，原文逐字：
//   - "KB_API_KEY 未配置（环境变量 KB_API_KEY 必需）"
//   - "RAG 服务返回错误: code=%s msg=%s"（%s = Python str(data.get("code"/"message"))，
//     缺键/None → "None"）
//   - "RAG 服务调用失败: %v"（网络错/超时/HTTP>=400；内层 errno 文案属语言层差异）
//
// env 读取时机：Python 模块导入期快照（KB_BASE_URL/KB_API_KEY/_START_TIME 均为
// common.py 顶层）——Go 用进程启动快照：包级 var cfg 在 main import 本包时经
// loadConfig() 读一次，retrieve 的鉴权头、health 的 kb_api_key_set 消费同一快照。
//
// 既知差异（记录在案）：
//   - 网络错内层文案：Python "<urlopen error [Errno 61] ...>" vs Go
//     "Post \"...\": dial tcp ...: connect: connection refused"（外壳逐字一致）；
//   - HTTP >= 400：Python urllib 抛 HTTPError（⊂ URLError，同壳捕获），Go net/http
//     默认不视为错误——主动仿真 Python 文案 "HTTP Error %d: %s"（http.StatusText）；
//   - 响应体非 JSON：Python json.JSONDecodeError 不在捕获元组内、原样上抛；Go 同样
//     不包外壳原样返回（解析错文案属语言层差异）；
//   - top_k 非整数入参：FastMCP schema 校验拒绝，Go GetInt 回退缺省 8
//     （与 terminalx timeout 同款偏差，对拍归一面不比）；
//   - content[:1500]：Python 按码点，Go []rune 切片对齐码点（原始字节切片会切碎
//     多字节字符）；
//   - schema：top_k integer（Python）vs number（mcp-go 无 integer 档）——对拍
//     tools/list 归一只比 names+required，天然豁免；
//   - uptime_seconds：round(time.time()-start, 3) 的 Python 银行家舍入 vs Go
//     math.Round 半远离零，仅在恰半界差异；整值浮点序列化 Python "5.0" vs Go "5"
//     （对拍走 whitelist 剥离，见 scripts/parity/whitelist.json）。
//
// 真相源：knowledge-base/common.py:40-105（_post_json/retrieve/health）、
// tools.py:7-17（retrieve/health 注册）；server.py:17（FastMCP("knowledge-base")）。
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

// ---- 配置快照（common.py:40-45 模块导入期 → Go 进程启动期）----

// config 配置快照：baseURL/apiKey 源自环境变量，datasetIDs 固化在代码
// （运维案例数据集，不设环境变量），startTime 供 health 的 uptime_seconds。
type config struct {
	baseURL    string
	apiKey     string
	datasetIDs []string
	startTime  time.Time
}

// defaultBaseURL KB_BASE_URL 缺省（common.py:40 逐字）。
const defaultBaseURL = "http://43.138.82.5:80"

// httpc RAGFlow 客户端：60s 总超时（Python urlopen(timeout=60) 等价）。
var httpc = &http.Client{Timeout: 60 * time.Second}

// newConfig 读一次环境变量（Python os.environ.get 语义：LookupEnv 区分「未设」与
// 「设为空串」，仅未设回落默认；rstrip("/") 全剥尾斜杠）。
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

// cfg 进程启动快照（对齐 Python 模块导入期；测试经 withCfg 覆写）。
var cfg = newConfig()

// ---- Python 语义辅助（falsy 链 / str() / dict.get 缺键缺省）----

// pyTruthy Python 真值（common.py:91 `score or similarity or 0` 的 falsy 判定）：
// None/false/0/0.0/"" 为假，其余为真。
func pyTruthy(v any) bool {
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

// pyStr Python str() 等价（错误串 %s 形态）：None→"None"、True/False、字符串原样、
// 其余 fmt %v（JSON 数值 float64 的整值输出 "100" 与 Python int 100 同形）。
func pyStr(v any) string {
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

// pyGet Python dict.get(key, default) 等价：仅键缺失回落 default（显式 null → nil，
// 不回落——与 Go 直接下标取值的零值语义不同）。
func pyGet(m map[string]any, key string, def any) any {
	if v, ok := m[key]; ok {
		return v
	}
	return def
}

// pyStrOrEmpty Python `(c.get("content") or "")` 等价：真值字符串原样，falsy
// （含 None/空串/false/0）回空串。真值非字符串（Python 会 str[:1500] TypeError 上抛）
// 属协议外输入，Go 回空串。
func pyStrOrEmpty(v any) string {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return ""
}

// codeIsZero Python `data.get("code") != 0` 等价：False/0/0.0 均视作 0（Python
// 数字比较），None/字符串/缺键 ≠ 0。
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

// truncateRunes Python s[:1500] 等价：按码点截断（字节切片会碎多字节字符）。
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// ---- RAGFlow 客户端（common.py:48-64 _post_json）----

// postJSON POST JSON 到 RAGFlow API，返回解析后的整体响应；网络错/超时/HTTP>=400
// 一律 "RAG 服务调用失败: %v" 外壳（Python URLError/TimeoutError/OSError 同壳；
// HTTPError ⊂ URLError，Python 文案 "HTTP Error 404: Not Found" 仿真同形）。
// 响应体非 JSON 不包外壳原样返回（Python JSONDecodeError 同样不在捕获元组内）。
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

// ---- retrieve（common.py:67-94）----

// match 命中分块（键序 = Python dict 插入序 chunk_id/content/dataset_id/score；
// chunk_id/dataset_id/score 为 any：Python dict.get 缺省/显式 null 会产出 ""/null）。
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

// retrieveBody 请求体（键序 = common.py:77 question/dataset_ids/top_k）。
type retrieveBody struct {
	Question   string   `json:"question"`
	DatasetIDs []string `json:"dataset_ids"`
	TopK       int      `json:"top_k"`
}

// clampTopK Python max(1, min(int(top_k), 20)) 等价（int() 由 handler 的 GetInt
// 承担；非法入参行为差异见包注释）。
func clampTopK(n int) int { return max(1, min(n, 20)) }

// retrieve 检索知识库文档分块。顺序钉点（common.py:71-79）：空 query 检查 →
// KB_API_KEY 检查 → POST。错误经 error 返回（消息原文 = Python RuntimeError 文本），
// handler 转 NewToolResultError。
func retrieve(query string, topK int) (any, error) {
	q := strings.TrimSpace(query)
	if query == "" || q == "" {
		// Python `{"query": query or "", "matches": []}`：空串回 ""，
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
			pyStr(data["code"]), pyStr(data["message"]))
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
			continue // Python `if not isinstance(c, dict): continue`
		}
		matches = append(matches, match{
			ChunkID:   pyGet(cm, "id", ""),
			Content:   truncateRunes(pyStrOrEmpty(cm["content"]), 1500),
			DatasetID: pyGet(cm, "dataset_id", ""),
			// score or similarity or 0：Python falsy 语义——0.0 同样回退 similarity。
			Score: pyScore(cm),
		})
	}
	return retrieveResult{Query: q, Matches: matches}, nil
}

// pyScore common.py:91 `c.get("score") or c.get("similarity") or 0` 等价：
// score 真值取 score，否则 similarity 真值取 similarity，否则 0（int）。
func pyScore(cm map[string]any) any {
	if pyTruthy(cm["score"]) {
		return cm["score"]
	}
	if pyTruthy(cm["similarity"]) {
		return cm["similarity"]
	}
	return 0
}

// ---- health（common.py:97-105）：纯内存，恒成功，不发网络 ----

// healthResult 字段序 = Python dict 插入序。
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

// ---- 工具注册（tools.py:7-17；docstring 逐字 = FastMCP description）----

// Register 注册 knowledge-base 的两工具（注册顺序对齐 tools.register；
// Python 工具名即函数名，无 server 前缀——实测 tools/list 订正 tools.py:1 的
// 「工具名前缀 = server 名」注释）。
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

// retrieveHandler retrieve：query 必填（缺失 = schema 违约 → isError，Python 侧由
// FastMCP 入参校验承担）；业务错误（无 key / code!=0 / 网络错）→ NewToolResultError
// （Python RuntimeError → isError 同构）。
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
