package decisionx

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	harnessprotocol "github.com/yi-nology/goagent-kernel/protocol"

	"git.enjoye.top/enjoydream/bianque/tools/serverkit"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// ---- 测试基建：假 System One 端点 + 客户端缓存重置 ----

// fakeSystemOne 起一个假 System One 端点（协议同 Jev/Laya），返回给定 answers。
func fakeSystemOne(t *testing.T, answers string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/systemone" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"laya-english","answers":` + answers +
			`,"usage":{"input_tokens":120,"output_tokens":0}}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// resetClient 清进程内客户端缓存（env 变了要重建）。
func resetClient(t *testing.T) {
	t.Helper()
	clientOnce = sync.Once{}
	clientVal = nil
	clientErr = nil
	t.Cleanup(func() { clientOnce = sync.Once{} })
}

// callTool 直调 handler，返回 content[0].text。
func callTool(t *testing.T, h server.ToolHandlerFunc, args map[string]any) string {
	t.Helper()
	req := mcp.CallToolRequest{}
	req.Params.Name = "decide"
	req.Params.Arguments = args
	res, err := h(context.Background(), req)
	if err != nil {
		t.Fatalf("handler err: %v", err)
	}
	if res == nil || len(res.Content) == 0 {
		t.Fatal("handler 返回空结果")
	}
	tc, ok := res.Content[0].(mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] 不是 TextContent: %T", res.Content[0])
	}
	return tc.Text
}

// ---- 注册快照 + 描述黄金指纹 ----

// goldenDescFingerprints 工具描述指纹（SHA-256）——描述是 LLM 触发面，防手滑漂移。
var goldenDescFingerprints = map[string]string{
	"decide": "8310b588f9bbce6a7fbb3d5c78dd086deb11f1c445646b5709f873fb42ccedb4",
}

func TestRegister(t *testing.T) {
	const name = "decisionx@register-test"
	_ = serverkit.Build(name, "0.1.0", Register)
	metas := serverkit.Tools(name)
	if len(metas) != len(goldenDescFingerprints) {
		t.Fatalf("注册 %d 个工具, want %d", len(metas), len(goldenDescFingerprints))
	}
	for _, m := range metas {
		want, ok := goldenDescFingerprints[m.Name]
		if !ok {
			t.Errorf("工具 %q 未登记指纹", m.Name)
			continue
		}
		if strings.TrimSpace(m.Desc) == "" {
			t.Errorf("%s 描述为空", m.Name)
			continue
		}
		sum := sha256.Sum256([]byte(m.Desc))
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s 描述指纹漂移: %s\n有意变更请更新 goldenDescFingerprints", m.Name, got)
		}
	}
}

// ---- 契约对拍：真实载荷 vs 声明 outputSchema ----

// TestConformanceOutputSchema 入册纪律：schema 必须**逐工具对拍载荷**后加——
// 正例=真实 payload 序列化产物必须过声明 schema；反例=漂移载荷必须被拒。
// 校验器与消费侧同源（agent-harness/protocol.ValidateStructured）。
func TestConformanceOutputSchema(t *testing.T) {
	srv := fakeSystemOne(t, `{"dept":{"type":"choice","choice":"billing","confidence":0.79,"probabilities":{"billing":0.86,"tech":0.14}},"risk":{"type":"noul","noul":0.95}}`)
	t.Setenv(envBaseURL, srv.URL)
	resetClient(t)

	raw := callTool(t, makeDecideHandler(), map[string]any{
		"state":          "billed twice",
		"questions":      `{"dept":{"type":"choice","instructions":"which team?","criteria":{"billing":"refunds","tech":"bugs"}}}`,
		"min_confidence": 0.5,
	})
	schema, ok := serverkit.OutputSchema("decisionx", "decide")
	if !ok {
		t.Fatal("decide 未在 outputSchema 注册表登记")
	}
	// 校验器吃的是 MCP 信封（structuredContent 通道）——与消费侧同口径。
	envelope := `{"structuredContent":` + raw + `}`
	if err := harnessprotocol.ValidateStructured(schema, envelope); err != nil {
		t.Fatalf("真实载荷违反声明 schema: %v\n载荷=%s", err, raw)
	}
	// 反例：漂移载荷（多余键）必须被拒——否则 schema 就是活条文。
	drift := `{"structuredContent":{"answers":{"dept":{"type":"choice","choice":"billing","confidence":0.79}},` +
		`"usage":{"input_tokens":1,"output_tokens":0},"unexpected":1}}`
	if err := harnessprotocol.ValidateStructured(schema, drift); err == nil {
		t.Fatal("漂移载荷应被 schema 拒（schema 是活条文）")
	}
}

// TestDecideFlow 端到端：state + questions → 答案 + uncertain 清单。
func TestDecideFlow(t *testing.T) {
	srv := fakeSystemOne(t, `{"dept":{"type":"choice","choice":"billing","confidence":0.79,"probabilities":{"billing":0.86,"tech":0.14}},"risky":{"type":"noul","noul":0.95},"level":{"type":"score","score":3.87,"confidence":0.42,"probabilities":{"0":0.02,"4":0.35},"legend":{"0":"low","1":"mid","2":"high"}}}`)
	t.Setenv(envBaseURL, srv.URL)
	t.Setenv(envModel, "english")
	resetClient(t)

	raw := callTool(t, makeDecideHandler(), map[string]any{
		"state": "billed twice, refund please",
		"questions": `{"dept":{"type":"choice","instructions":"which team?","criteria":{"billing":"refunds","tech":"bugs"}},` +
			`"risky":{"type":"noul","instructions":"destructive?"},` +
			`"level":{"type":"score","instructions":"how bad?","criteria":["low","mid","high"]}}`,
		"min_confidence": 0.5,
	})
	var out struct {
		Model   string `json:"model"`
		Answers map[string]struct {
			Type       string             `json:"type"`
			Choice     string             `json:"choice"`
			Noul       *float64           `json:"noul"`
			Score      *float64           `json:"score"`
			Confidence *float64           `json:"confidence"`
			Probabs    map[string]float64 `json:"probabilities"`
		} `json:"answers"`
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
		MinConfidence float64  `json:"min_confidence"`
		Uncertain     []string `json:"uncertain"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("出参不是合法 JSON: %v\n%s", err, raw)
	}
	if out.Model != "laya-english" {
		t.Errorf("model = %q", out.Model)
	}
	if out.Answers["dept"].Choice != "billing" {
		t.Errorf("choice = %q", out.Answers["dept"].Choice)
	}
	if out.Answers["risky"].Noul == nil || *out.Answers["risky"].Noul != 0.95 {
		t.Errorf("noul = %#v", out.Answers["risky"].Noul)
	}
	if out.Answers["level"].Score == nil || *out.Answers["level"].Score != 3.87 {
		t.Errorf("score = %#v", out.Answers["level"].Score)
	}
	if out.Usage.InputTokens != 120 {
		t.Errorf("usage = %#v", out.Usage)
	}
	// 门槛 0.5：dept 置信 0.79 过；level 置信 0.42 不过；risky 是 noul，
	// 有效置信度 |2*0.95-1|=0.9 ⇒ 过。
	if len(out.Uncertain) != 1 || out.Uncertain[0] != "level" {
		t.Errorf("uncertain = %#v, want [level]", out.Uncertain)
	}
	if out.MinConfidence != 0.5 {
		t.Errorf("min_confidence 回显 = %v", out.MinConfidence)
	}
}

// TestDecideNotConfigured 未配置端点 ⇒ 工具如实报错（不静默空答）。
func TestDecideNotConfigured(t *testing.T) {
	t.Setenv(envBaseURL, "")
	resetClient(t)
	raw := callTool(t, makeDecideHandler(), map[string]any{
		"state":     "x",
		"questions": `{"a":{"type":"noul","instructions":"?"}}`,
	})
	if !strings.Contains(raw, "\"error\"") {
		t.Fatalf("未配置应返回错误信封: %s", raw)
	}
}

// TestParseQuestions 组题解析：三种题型 + 非法题型/非法 JSON。
func TestParseQuestions(t *testing.T) {
	qs, err := parseQuestions(`{"c":{"type":"choice","instructions":"i","criteria":{"a":"desc"}},"s":{"type":"score","criteria":["l0","l1"]},"n":{"type":"noul"}}`)
	if err != nil {
		t.Fatalf("parseQuestions: %v", err)
	}
	if len(qs) != 3 {
		t.Fatalf("题数 = %d", len(qs))
	}
	crit, ok := qs["c"].Criteria.(map[string]string)
	if !ok || crit["a"] != "desc" {
		t.Errorf("choice criteria = %#v", qs["c"].Criteria)
	}
	levels, ok := qs["s"].Criteria.([]string)
	if !ok || len(levels) != 2 || levels[1] != "l1" {
		t.Errorf("score criteria = %#v", qs["s"].Criteria)
	}
	if qs["n"].Criteria != nil {
		t.Errorf("noul 不应有 criteria: %#v", qs["n"].Criteria)
	}
	if _, err := parseQuestions(`{"x":{"type":"bool"}}`); err == nil {
		t.Error("非法题型应报错")
	}
	if _, err := parseQuestions(`not json`); err == nil {
		t.Error("非法 JSON 应报错")
	}
	if _, err := parseQuestions(`{}`); err == nil {
		t.Error("空题集应报错")
	}
	// 判据位给 null（Jev SDK 的写法）不应打断整次决策。
	if _, err := parseQuestions(`{"c":{"type":"choice","criteria":{"a":null}}}`); err != nil {
		t.Errorf("null 判据不应报错: %v", err)
	}
}

// TestParseState state 传 JSON 对象则按对象传，否则按原文。
func TestParseState(t *testing.T) {
	if _, ok := parseState(`{"body":"hi"}`).(map[string]any); !ok {
		t.Error("JSON 对象 state 应解析为对象")
	}
	if got := parseState("plain text"); got != "plain text" {
		t.Errorf("纯文本 state = %#v", got)
	}
}

// TestConfigured 自检语义：只报"配了"，不谎报"通"。
func TestConfigured(t *testing.T) {
	t.Setenv(envBaseURL, "")
	ok, detail := Configured()
	if ok {
		t.Error("未配置时 ok 应为 false")
	}
	if !strings.Contains(detail, "未配置") {
		t.Errorf("detail = %q", detail)
	}
	t.Setenv(envBaseURL, "http://127.0.0.1:8000")
	t.Setenv(envModel, "multilingual")
	t.Setenv(envAPIKey, "k")
	ok, detail = Configured()
	if !ok {
		t.Error("已配置时 ok 应为 true")
	}
	if !strings.Contains(detail, "multilingual") || !strings.Contains(detail, "api_key=已设置") {
		t.Errorf("detail = %q", detail)
	}
}
