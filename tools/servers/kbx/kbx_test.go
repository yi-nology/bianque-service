package kbx

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"git.enjoye.top/enjoydream/bianque/tools/legacypath"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
)

// ---- 测试基建：cfg 快照注入 + httptest 假 RAGFlow ----

// testDS 固化数据集 ID（common.py OPS_DATASET_IDS 逐字）。
const testDS = "6275de4c811011f1bf7b73f5dd68c055"

// withCfg 注入测试配置快照（生产快照 = 包级 var 进程启动时读一次；测试显式覆写，
// 结束恢复）。
func withCfg(t *testing.T, baseURL, apiKey string) {
	t.Helper()
	prev := cfg
	cfg = config{
		baseURL:    baseURL,
		apiKey:     apiKey,
		datasetIDs: []string{testDS},
		startTime:  time.Now(),
	}
	t.Cleanup(func() { cfg = prev })
}

// capturedReq 假 RAGFlow 捕获到的单个请求。
type capturedReq struct {
	method      string
	path        string
	auth        string
	contentType string
	body        []byte
}

// newFakeRAG 起一个假 RAGFlow：以 status 应答 POST，respBodies 按请求序逐个应答
// （耗尽后重复最后一个），并记录全部请求。
func newFakeRAG(t *testing.T, status int, respBodies ...string) (*httptest.Server, *[]capturedReq) {
	t.Helper()
	got := &[]capturedReq{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(body)
		*got = append(*got, capturedReq{
			method:      r.Method,
			path:        r.URL.Path,
			auth:        r.Header.Get("Authorization"),
			contentType: r.Header.Get("Content-Type"),
			body:        body,
		})
		resp := ""
		if len(respBodies) > 0 {
			if len(*got)-1 < len(respBodies) {
				resp = respBodies[len(*got)-1]
			} else {
				resp = respBodies[len(respBodies)-1]
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(resp))
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

// newDeadRAG 起一个立即关闭的假 RAGFlow（连接拒绝 → 网络错分支）。
func newDeadRAG(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()
	return url
}

// callTool 直调 handler，返回 content[0].text 与 isError。
func callTool(t *testing.T, h server.ToolHandlerFunc, args map[string]any) (string, bool) {
	t.Helper()
	res, err := h(context.Background(), mcp.CallToolRequest{
		Params: mcp.CallToolParams{Arguments: args},
	})
	if err != nil {
		t.Fatalf("handler 返回协议层 error: %v", err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("content 条数 = %d, want 1", len(res.Content))
	}
	tc, ok := res.Content[0].(mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] 类型 %T, want mcp.TextContent", res.Content[0])
	}
	return tc.Text, res.IsError
}

// ---- 配置快照：进程启动读一次（Python 模块导入期等价）----

func TestConfigSnapshot(t *testing.T) {
	// KB_BASE_URL/KB_API_KEY 均未设置：base_url = 默认值（rstrip("/") 后形态不变），
	// key 空，数据集固化，uptime 从快照时刻起算。
	t.Setenv("KB_BASE_URL", "") // 先占位，下面真正 unset
	_ = os.Unsetenv("KB_BASE_URL")
	_ = os.Unsetenv("KB_API_KEY")
	c := newConfig()
	if c.baseURL != "http://43.138.82.5:80" {
		t.Errorf("baseURL = %q, want 默认 http://43.138.82.5:80", c.baseURL)
	}
	if c.apiKey != "" {
		t.Errorf("apiKey = %q, want 空", c.apiKey)
	}
	if len(c.datasetIDs) != 1 || c.datasetIDs[0] != testDS {
		t.Errorf("datasetIDs = %v, want [%s]（固化）", c.datasetIDs, testDS)
	}
	if time.Since(c.startTime) > 5*time.Second {
		t.Errorf("startTime 过旧: %v", c.startTime)
	}

	// KB_BASE_URL 尾部斜杠全剥（Python rstrip("/")）；设但空 = 空串（os.environ.get
	// 语义：设了空值返回空值，不回落默认——LookupEnv 对齐）。
	for _, tc := range []struct{ raw, want string }{
		{"http://x.example:9000/", "http://x.example:9000"},
		{"http://x.example:9000///", "http://x.example:9000"},
		{"", ""},
	} {
		t.Setenv("KB_BASE_URL", tc.raw)
		if got := newConfig().baseURL; got != tc.want {
			t.Errorf("KB_BASE_URL=%q → baseURL = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

// ---- 场景 1：retrieve 成功路径——请求形态 + chunks 映射（含 falsy 回退链）----

func TestRetrieveSuccessMapping(t *testing.T) {
	srv, got := newFakeRAG(t, 200, `{"code":0,"data":{"chunks":[
		{"id":"c1","content":"`+strings.Repeat("汉", 1600)+`","dataset_id":"d1","score":0.87},
		{"id":"c2","content":"hello","dataset_id":"d2","score":0.0,"similarity":0.55},
		{"content":"x"},
		"not-a-dict",
		{"id":null,"content":null,"dataset_id":null,"score":false,"similarity":""}
	]}}`)
	withCfg(t, srv.URL, "sk-test")
	h := retrieveHandler()

	text, isErr := callTool(t, h, map[string]any{"query": "  gluster OOM 排查 "})
	if isErr {
		t.Fatalf("isError = true, want false; text=%s", text)
	}

	// 请求形态：POST /api/v1/retrieval，Bearer key，application/json，
	// body = question(strip)/dataset_ids(固化)/top_k(默认 8)。
	if len(*got) != 1 {
		t.Fatalf("请求数 = %d, want 1", len(*got))
	}
	req := (*got)[0]
	if req.method != http.MethodPost || req.path != "/api/v1/retrieval" {
		t.Errorf("请求 = %s %s, want POST /api/v1/retrieval", req.method, req.path)
	}
	if req.auth != "Bearer sk-test" {
		t.Errorf("Authorization = %q, want %q", req.auth, "Bearer sk-test")
	}
	if req.contentType != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", req.contentType)
	}
	var body struct {
		Question   string   `json:"question"`
		DatasetIDs []string `json:"dataset_ids"`
		TopK       int      `json:"top_k"`
	}
	if err := json.Unmarshal(req.body, &body); err != nil {
		t.Fatalf("请求体非 JSON: %v", err)
	}
	if body.Question != "gluster OOM 排查" {
		t.Errorf("question = %q, want strip 后 %q", body.Question, "gluster OOM 排查")
	}
	if len(body.DatasetIDs) != 1 || body.DatasetIDs[0] != testDS {
		t.Errorf("dataset_ids = %v, want 固化 [%s]", body.DatasetIDs, testDS)
	}
	if body.TopK != 8 {
		t.Errorf("top_k = %d, want 缺省 8", body.TopK)
	}

	// 响应映射：query=strip 后原文；score falsy 链 score→similarity→0
	// （0.0 是 falsy——chunk c2 必须回退 0.55）；content[:1500] 按码点；
	// 非 dict chunk 跳过；缺键 id/dataset_id → ""；显式 null → null。
	want := fmt.Sprintf(`{"query":"gluster OOM 排查","matches":[`+
		`{"chunk_id":"c1","content":%q,"dataset_id":"d1","score":0.87},`+
		`{"chunk_id":"c2","content":"hello","dataset_id":"d2","score":0.55},`+
		`{"chunk_id":"","content":"x","dataset_id":"","score":0},`+
		`{"chunk_id":null,"content":"","dataset_id":null,"score":0}]}`,
		strings.Repeat("汉", 1500))
	if text != want {
		t.Errorf("text =\n%s\nwant\n%s", text, want)
	}
}

// ---- 场景 2：code != 0 → isError，text = "RAG 服务返回错误: code=%s msg=%s" ----

func TestRetrieveCodeNonZero(t *testing.T) {
	srv, got := newFakeRAG(t, 200,
		`{"code":100,"message":"token 无效","data":null}`,
		`{"code":4292}`)
	withCfg(t, srv.URL, "sk-test")
	text, isErr := callTool(t, retrieveHandler(), map[string]any{"query": "q"})
	if !isErr {
		t.Fatalf("isError = false, want true; text=%s", text)
	}
	want := "RAG 服务返回错误: code=100 msg=token 无效"
	if text != want {
		t.Errorf("text = %q, want %q", text, want)
	}
	if len(*got) != 1 {
		t.Fatalf("请求数 = %d, want 1", len(*got))
	}

	// message 缺失：Python data.get("message") → None → str(None) = "None"。
	text2, isErr2 := callTool(t, retrieveHandler(), map[string]any{"query": "q"})
	if !isErr2 {
		t.Fatalf("isError = false, want true; text=%s", text2)
	}
	want2 := "RAG 服务返回错误: code=4292 msg=None"
	if text2 != want2 {
		t.Errorf("text = %q, want %q", text2, want2)
	}
}

// ---- 场景 3：网络错 / HTTP 错 → isError，text = "RAG 服务调用失败: ..." ----

func TestRetrieveNetworkError(t *testing.T) {
	withCfg(t, newDeadRAG(t), "sk-test")
	text, isErr := callTool(t, retrieveHandler(), map[string]any{"query": "q"})
	if !isErr {
		t.Fatalf("isError = false, want true; text=%s", text)
	}
	// 外壳逐字一致；内层 errno 文案属语言层差异（Python "<urlopen error ...>"
	// vs Go "Post ...: dial tcp ..."，NOTES 已知偏差）。
	if !strings.HasPrefix(text, "RAG 服务调用失败: ") {
		t.Errorf("text = %q, want 前缀 %q", text, "RAG 服务调用失败: ")
	}

	// HTTP 非 2xx：Python urllib 抛 HTTPError（⊂ URLError）同壳，
	// 文案 "HTTP Error 500: Internal Server Error"——Go 主动仿真同形。
	srv500, _ := newFakeRAG(t, 500, `{"code":1}`)
	withCfg(t, srv500.URL, "sk-test")
	text2, isErr2 := callTool(t, retrieveHandler(), map[string]any{"query": "q"})
	if !isErr2 {
		t.Fatalf("isError = false, want true; text=%s", text2)
	}
	want2 := "RAG 服务调用失败: HTTP Error 500: Internal Server Error"
	if text2 != want2 {
		t.Errorf("text = %q, want %q", text2, want2)
	}
}

// ---- 场景 4：top_k 夹取 1..20（max(1, min(int(top_k), 20))）----

func TestRetrieveTopKClamp(t *testing.T) {
	srv, got := newFakeRAG(t, 200, `{"code":0,"data":{"chunks":[]}}`)
	withCfg(t, srv.URL, "sk-test")
	for _, tc := range []struct{ in, want int }{
		{0, 1}, {-3, 1}, {1, 1}, {8, 8}, {20, 20}, {25, 20}, {100, 20},
	} {
		if _, isErr := callTool(t, retrieveHandler(), map[string]any{"query": "q", "top_k": tc.in}); isErr {
			t.Fatalf("top_k=%d: isError = true", tc.in)
		}
	}
	if len(*got) != len([]int{0, -3, 1, 8, 20, 25, 100}) {
		t.Fatalf("请求数 = %d, want 7", len(*got))
	}
	for i, tc := range []struct{ in, want int }{
		{0, 1}, {-3, 1}, {1, 1}, {8, 8}, {20, 20}, {25, 20}, {100, 20},
	} {
		var body struct {
			TopK int `json:"top_k"`
		}
		if err := json.Unmarshal((*got)[i].body, &body); err != nil {
			t.Fatalf("第 %d 个请求体非 JSON: %v", i, err)
		}
		if body.TopK != tc.want {
			t.Errorf("top_k=%d → 发送 %d, want 夹取 %d", tc.in, body.TopK, tc.want)
		}
	}
}

// ---- 场景 5：空/纯空白 query → {"query":<原文>,"matches":[]}，不发请求 ----

func TestRetrieveEmptyQueryNoRequest(t *testing.T) {
	// 无 key 也先行（Python 顺序：空 query 检查在 KB_API_KEY 检查之前）；
	// cfg 指向活假服务——若实现误发请求，计数非零即失败。
	srv, got := newFakeRAG(t, 200, `{"code":0,"data":{"chunks":[]}}`)
	withCfg(t, srv.URL, "")
	for _, tc := range []struct{ in, want string }{
		{"", ""}, // query 为 "" → query or "" → ""
		{"   ", "   "},
		{" \t\n ", " \t\n "}, // Python 回传原文（非 strip 后）
	} {
		text, isErr := callTool(t, retrieveHandler(), map[string]any{"query": tc.in})
		if isErr {
			t.Fatalf("query=%q: isError = true; text=%s", tc.in, text)
		}
		want := fmt.Sprintf(`{"query":%q,"matches":[]}`, tc.want)
		if text != want {
			t.Errorf("query=%q → text = %s, want %s", tc.in, text, want)
		}
	}
	if len(*got) != 0 {
		t.Errorf("请求数 = %d, want 0（空 query 不发网络）", len(*got))
	}
}

// ---- 场景 6：无 key → isError，text = KB_API_KEY 未配置原文；不发请求 ----

func TestRetrieveNoAPIKey(t *testing.T) {
	srv, got := newFakeRAG(t, 200, `{"code":0,"data":{"chunks":[]}}`)
	withCfg(t, srv.URL, "")
	text, isErr := callTool(t, retrieveHandler(), map[string]any{"query": "gluster"})
	if !isErr {
		t.Fatalf("isError = false, want true; text=%s", text)
	}
	want := "KB_API_KEY 未配置（环境变量 KB_API_KEY 必需）"
	if text != want {
		t.Errorf("text = %q, want %q", text, want)
	}
	if len(*got) != 0 {
		t.Errorf("请求数 = %d, want 0（无 key 不发网络）", len(*got))
	}
}

// ---- health：纯内存（不发网络），字段序/取值同 common.health ----

func TestHealth(t *testing.T) {
	for _, tc := range []struct {
		baseURL, apiKey string
		keySet          bool
	}{
		{"http://10.9.8.7:9000", "sk-x", true},
		{"http://43.138.82.5:80", "", false},
	} {
		withCfg(t, tc.baseURL, tc.apiKey)
		text, isErr := callTool(t, healthHandler(), nil)
		if isErr {
			t.Fatalf("isError = true, want false; text=%s", text)
		}
		var h struct {
			Status        string   `json:"status"`
			Mode          string   `json:"mode"`
			BaseURL       string   `json:"base_url"`
			DatasetIDs    []string `json:"dataset_ids"`
			KBAPIKeySet   bool     `json:"kb_api_key_set"`
			UptimeSeconds float64  `json:"uptime_seconds"`
		}
		if err := json.Unmarshal([]byte(text), &h); err != nil {
			t.Fatalf("health 非 JSON: %v", err)
		}
		if h.Status != "ok" || h.Mode != "rag" {
			t.Errorf("status/mode = %q/%q, want ok/rag", h.Status, h.Mode)
		}
		if h.BaseURL != tc.baseURL {
			t.Errorf("base_url = %q, want %q", h.BaseURL, tc.baseURL)
		}
		if len(h.DatasetIDs) != 1 || h.DatasetIDs[0] != testDS {
			t.Errorf("dataset_ids = %v, want [%s]", h.DatasetIDs, testDS)
		}
		if h.KBAPIKeySet != tc.keySet {
			t.Errorf("kb_api_key_set = %v, want %v", h.KBAPIKeySet, tc.keySet)
		}
		if h.UptimeSeconds < 0 || h.UptimeSeconds > 5 {
			t.Errorf("uptime_seconds = %v, want [0,5] 内（进程启动起算 round3）", h.UptimeSeconds)
		}
		// 键序 = Python dict 插入序；uptime_seconds 收尾。
		wantOrder := `{"status":"ok","mode":"rag","base_url":"` + tc.baseURL +
			`","dataset_ids":["` + testDS + `"],"kb_api_key_set":`
		if !strings.HasPrefix(text, wantOrder) || !strings.HasSuffix(text, `"uptime_seconds":`+fmt.Sprint(h.UptimeSeconds)+`}`) {
			t.Errorf("键序/形态异常: %s", text)
		}
	}
}

// ---- health 不发网络：baseURL 指向不可连端口也恒成功（纯内存构造）----

func TestHealthPureMemory(t *testing.T) {
	withCfg(t, "http://127.0.0.1:1", "sk-any")
	text, isErr := callTool(t, healthHandler(), nil)
	if isErr {
		t.Fatalf("isError = true, want false; text=%s", text)
	}
	var h map[string]any
	if err := json.Unmarshal([]byte(text), &h); err != nil {
		t.Fatalf("health 非 JSON: %v", err)
	}
	if len(h) != 6 {
		t.Errorf("health 键数 = %d, want 6", len(h))
	}
}

// ---- Register：两工具注册序/描述逐字/schema required；manifest 消费同一注册面 ----

func TestRegister(t *testing.T) {
	const name = "knowledge-base@register-test"
	srv := serverkit.Build(name, "0.1.0", Register)
	metas := serverkit.Tools(name)
	wantNames := []string{"retrieve", "health"}
	if len(metas) != len(wantNames) {
		t.Fatalf("注册 %d 个工具, want %d", len(metas), len(wantNames))
	}
	src := legacypath.PySource(t, "knowledge-base", "tools.py")
	text := string(src)
	for i, m := range metas {
		if m.Name != wantNames[i] {
			t.Errorf("metas[%d].Name = %q, want %q", i, m.Name, wantNames[i])
		}
		if strings.TrimSpace(m.Desc) == "" {
			t.Errorf("%s 描述为空", wantNames[i])
			continue
		}
		// 描述逐字 tripwire：desc 首行必须 = tools.py 对应 docstring 首行原文。
		first := m.Desc
		if j := strings.IndexByte(first, '\n'); j >= 0 {
			first = first[:j]
		}
		if !strings.Contains(text, first) {
			t.Errorf("%s 描述首行未在 tools.py 逐字命中:\n  %s", wantNames[i], first)
		}
	}
	// schema required（parity 对齐面）：retrieve=[query]，health=[]；top_k 缺省 8。
	resp := srv.HandleMessage(context.Background(),
		json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	b, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal tools/list: %v", err)
	}
	var lm struct {
		Result struct {
			Tools []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				InputSchema struct {
					Required   []string       `json:"required"`
					Properties map[string]any `json:"properties"`
				} `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(b, &lm); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	if len(lm.Result.Tools) != 2 {
		t.Fatalf("tools/list %d 个工具, want 2", len(lm.Result.Tools))
	}
	// 按 name 查找比对（mcp-go tools/list 顺序不保注册序；对拍归一也比名字集合）。
	byName := map[string]int{}
	for i, tl := range lm.Result.Tools {
		byName[tl.Name] = i
	}
	for _, w := range wantNames {
		i, ok := byName[w]
		if !ok {
			t.Fatalf("tools/list 缺 %s", w)
		}
		tl := lm.Result.Tools[i]
		wantReq := []string{}
		if w == "retrieve" {
			wantReq = []string{"query"}
			tk, ok := tl.InputSchema.Properties["top_k"].(map[string]any)
			if !ok || tk["default"] != float64(8) {
				t.Errorf("retrieve.top_k 缺省 = %v, want 8", tl.InputSchema.Properties["top_k"])
			}
		}
		got := append([]string(nil), tl.InputSchema.Required...)
		if len(got) != len(wantReq) {
			t.Errorf("%s required = %v, want %v", w, got, wantReq)
			continue
		}
		for j := range wantReq {
			if got[j] != wantReq[j] {
				t.Errorf("%s required = %v, want %v", w, got, wantReq)
			}
		}
	}

	// manifest 单源互检已上移 manifest 包测试（catalog 组合根：server 测试不反向引用 manifest）。
}
