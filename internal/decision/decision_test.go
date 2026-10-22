package decision

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestDecideProtocolWire 对拍请求面：路径、鉴权头、请求体形状（state/questions/
// model/min_confidence）。决策模型接错了字段是**静默失真**（模型照常应答，
// 只是没按你以为的问法答），所以请求面必须逐字钉。
func TestDecideProtocolWire(t *testing.T) {
	var gotPath, gotAuth, gotCT string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotCT = r.Header.Get("Content-Type")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"jev-1.13.0","answers":{"dept":{"type":"choice","choice":"billing","confidence":0.79,"probabilities":{"billing":0.86,"tech":0.14}}},"usage":{"input_tokens":349,"output_tokens":58}}`))
	}))
	defer srv.Close()

	c, err := New(Config{BaseURL: srv.URL, APIKey: "sk-test", Model: "jev-1.13.0"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	thr := 0.55
	res, err := c.Decide(context.Background(), Request{
		State: map[string]any{"body": "billed twice"},
		Questions: map[string]Question{
			"dept": {Type: TypeChoice, Instructions: "which team?", Criteria: map[string]string{"billing": "refunds", "tech": "bugs"}},
		},
		MinConfidence: &thr,
	})
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if gotPath != Path {
		t.Errorf("path = %q, want %q", gotPath, Path)
	}
	if gotAuth != "Bearer sk-test" {
		t.Errorf("Authorization = %q, want %q", gotAuth, "Bearer sk-test")
	}
	if gotCT != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", gotCT)
	}
	if got, ok := gotBody["state"].(map[string]any); !ok || got["body"] != "billed twice" {
		t.Errorf("state 形状不对: %#v", gotBody["state"])
	}
	q, ok := gotBody["questions"].(map[string]any)
	if !ok {
		t.Fatalf("questions 未序列化: %#v", gotBody["questions"])
	}
	dept, ok := q["dept"].(map[string]any)
	if !ok {
		t.Fatalf("questions.dept 未序列化: %#v", q)
	}
	if dept["type"] != "choice" || dept["instructions"] != "which team?" {
		t.Errorf("题面不对: %#v", dept)
	}
	if gotBody["model"] != "jev-1.13.0" {
		t.Errorf("model = %#v, want 客户端默认模型", gotBody["model"])
	}
	if gotBody["min_confidence"] != 0.55 {
		t.Errorf("min_confidence = %#v, want 0.55", gotBody["min_confidence"])
	}
	// 响应解析
	a, ok := res.Answer("dept")
	if !ok {
		t.Fatalf("缺 dept 答案: %#v", res.Answers)
	}
	if a.Choice != "billing" {
		t.Errorf("choice = %q, want billing", a.Choice)
	}
	if a.Confidence == nil || *a.Confidence != 0.79 {
		t.Errorf("confidence = %#v, want 0.79", a.Confidence)
	}
	if res.Usage.InputTokens != 349 || res.Usage.OutputTokens != 58 {
		t.Errorf("usage = %#v, want 349/58", res.Usage)
	}
}

// TestDecideGoldenResponse 对拍**官方文档给出的响应样例**（逐字）：三个原语
// 同回一次应答（一次前向 pass 答所有题）——这是决策模型的主卖点，也是
// 「响应信封形状漂移」的护栏。
func TestDecideGoldenResponse(t *testing.T) {
	const golden = `{
	  "model": "jev-1.13.0",
	  "answers": {
	    "is_urgent": {"type": "noul", "noul": 0.95},
	    "department": {
	      "type": "choice",
	      "choice": "billing",
	      "confidence": 0.79,
	      "probabilities": {"billing": 0.86, "technical": 0.14, "sales": 0.0}
	    }
	  },
	  "usage": {"input_tokens": 349, "output_tokens": 58}
	}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(golden))
	}))
	defer srv.Close()
	c, _ := New(Config{BaseURL: srv.URL})
	res, err := c.Decide(context.Background(), Request{
		State: "billed twice",
		Questions: map[string]Question{
			"is_urgent":  {Type: TypeNoul, Instructions: "urgent?"},
			"department": {Type: TypeChoice, Instructions: "which dept?", Criteria: map[string]string{"billing": "", "technical": "", "sales": ""}},
		},
	})
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if len(res.Answers) != 2 {
		t.Fatalf("答案数 = %d, want 2", len(res.Answers))
	}
	ur, _ := res.Answer("is_urgent")
	if ur.Type != TypeNoul || ur.Noul == nil || *ur.Noul != 0.95 {
		t.Errorf("noul 答案不对: %#v", ur)
	}
	// noul 无 confidence 字段 ⇒ 有效置信度取 |2p−1| = 0.90
	if conf, ok := ur.EffectiveConfidence(); !ok || conf < 0.8999 || conf > 0.9001 {
		t.Errorf("noul 有效置信度 = %v(%v), want 0.9", conf, ok)
	}
	dep, _ := res.Answer("department")
	if dep.Choice != "billing" {
		t.Errorf("choice = %q, want billing", dep.Choice)
	}
	if len(dep.Probabilities) != 3 {
		t.Errorf("probabilities = %#v, want 3 项", dep.Probabilities)
	}
}

// TestEffectiveConfidenceNoul noul 的 |2p−1| 公式：p=0.5 ⇒ 0（不确信），
// p=0/1 ⇒ 1（确信）。
func TestEffectiveConfidenceNoul(t *testing.T) {
	for _, tc := range []struct {
		p    float64
		want float64
	}{{0.5, 0}, {0.95, 0.9}, {0.05, 0.9}, {1, 1}, {0, 1}} {
		a := Answer{Type: TypeNoul, Noul: &tc.p}
		got, ok := a.EffectiveConfidence()
		if !ok {
			t.Fatalf("p=%v 有效置信度缺失", tc.p)
		}
		if got < tc.want-1e-9 || got > tc.want+1e-9 {
			t.Errorf("p=%v 有效置信度 = %v, want %v", tc.p, got, tc.want)
		}
	}
}

// TestDecideScoreAnswer 评分题：档位索引 0-indexed + legend + 逐档概率。
func TestDecideScoreAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"model":"laya-english","answers":{"urgency":{"type":"score","score":3.87,"confidence":0.42,"probabilities":{"0":0.02,"1":0.05,"2":0.13,"3":0.45,"4":0.35},"legend":{"0":"not urgent","1":"soon","2":"blocking","3":"critical","4":"p0"}}},"usage":{"input_tokens":120,"output_tokens":0}}`))
	}))
	defer srv.Close()
	c, _ := New(Config{BaseURL: srv.URL})
	res, err := c.Decide(context.Background(), Request{
		State:     "prod is down",
		Questions: map[string]Question{"urgency": {Type: TypeScore, Instructions: "how urgent?", Criteria: []string{"not urgent", "soon", "blocking", "critical", "p0"}}},
	})
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	a, _ := res.Answer("urgency")
	if a.Score == nil || *a.Score != 3.87 {
		t.Errorf("score = %#v, want 3.87", a.Score)
	}
	// legend 真机是**对象**（索引→档位），不是数组（官方文档样例写成数组，实测会解析失败）。
	if len(a.Legend) != 5 || a.Legend["4"] != "p0" {
		t.Errorf("legend = %#v（真机形状=对象 索引→档位）", a.Legend)
	}
	if res.Usage.OutputTokens != 0 {
		t.Errorf("决策模型 output token 应为 0（不生成文本），got %d", res.Usage.OutputTokens)
	}
}

// TestDecideAPIErrors 端点非 2xx ⇒ APIError（带状态码与响应片段）；
// 调用方据此回落，不把端点故障吞成"没答案"。
func TestDecideAPIErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"rate limited"}`))
	}))
	defer srv.Close()
	c, _ := New(Config{BaseURL: srv.URL})
	_, err := c.Decide(context.Background(), Request{
		State:     "x",
		Questions: map[string]Question{"a": {Type: TypeNoul}},
	})
	if err == nil {
		t.Fatal("429 应返错")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("错误类型 = %T, want *APIError", err)
	}
	if apiErr.Status != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", apiErr.Status)
	}
	if !strings.Contains(apiErr.Error(), "rate limited") {
		t.Errorf("错误文案应带响应片段: %q", apiErr.Error())
	}
}

// TestNewNotConfigured 未配置 ⇒ ErrNotConfigured（不是"配了但不生效"）。
func TestNewNotConfigured(t *testing.T) {
	if _, err := New(Config{}); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v, want ErrNotConfigured", err)
	}
	if _, err := New(Config{BaseURL: "   "}); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("空白 base_url err = %v, want ErrNotConfigured", err)
	}
}

// TestDecideBadRequest 组题自检：空题集 / 非法题型 ⇒ 本地拒（不发请求）。
func TestDecideBadRequest(t *testing.T) {
	c, _ := New(Config{BaseURL: "http://127.0.0.1:1"})
	if _, err := c.Decide(context.Background(), Request{State: "x"}); err == nil {
		t.Error("空题集应返错")
	}
	_, err := c.Decide(context.Background(), Request{
		State:     "x",
		Questions: map[string]Question{"a": {Type: "bool"}},
	})
	if err == nil || !strings.Contains(err.Error(), "题型非法") {
		t.Errorf("err = %v, want 题型非法", err)
	}
}

// TestDecideTimeout 端点挂死 ⇒ 超时返错（fail-open 由调用方做，本包不吞）。
func TestDecideTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(500 * time.Millisecond)
	}))
	defer srv.Close()
	c, _ := New(Config{BaseURL: srv.URL, Timeout: 50 * time.Millisecond})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.Decide(ctx, Request{State: "x", Questions: map[string]Question{"a": {Type: TypeNoul}}}); err == nil {
		t.Fatal("超时应返错")
	}
}

// TestDecideUnreachable 端点不可达 ⇒ 返错（调用方回落 LLM 的前提）。
func TestDecideUnreachable(t *testing.T) {
	c, _ := New(Config{BaseURL: "http://127.0.0.1:1", Timeout: 200 * time.Millisecond})
	if _, err := c.Decide(context.Background(), Request{State: "x", Questions: map[string]Question{"a": {Type: TypeNoul}}}); err == nil {
		t.Fatal("端点不可达应返错")
	}
}

// TestEffectiveConfidenceLocalFormula 置信度口径**本地算**（跨后端单源）：
// 后端给的 confidence 口径不一（Laya 的 choice 自有公式、noul 直接给 p），
// 故判定面一律按 Jev 公开公式从概率分布算；分布缺失时才回落端点值。
//
// 判据数据取自**真机 Laya 实测**（2026-10-22，127.0.0.1:8000）：
// choice 3 选 1、p_top=0.9808 ⇒ 本地算 0.9712 = 端点的 x_jev_confidence；
// score 4 档 ⇒ 本地算 0.6769 = 端点的 x_jev_confidence。
func TestEffectiveConfidenceLocalFormula(t *testing.T) {
	// 真机 choice 响应（原样）：端点 confidence=0.9013（自有公式），x_jev_confidence=0.9712。
	choice := Answer{
		Type: TypeChoice,
		Probabilities: map[string]float64{
			"billing": 0.9808, "technical": 0.0098, "sales": 0.0094,
		},
		Confidence:     ptrF(0.9013),
		XJevConfidence: ptrF(0.9712),
	}
	got, ok := choice.EffectiveConfidence()
	if !ok {
		t.Fatal("choice 有效置信度缺失")
	}
	if got < 0.9711 || got > 0.9713 {
		t.Errorf("choice 有效置信度 = %v, want 0.9712（(N·p_top−1)/(N−1)）", got)
	}
	if choice.XJevConfidence == nil || *choice.XJevConfidence != 0.9712 {
		t.Errorf("x_jev_confidence 未解析: %#v", choice.XJevConfidence)
	}
	// 真机 score 响应：4 档，m=2，MAD=1 ⇒ 1−0.3231=0.6769。
	score := Answer{
		Type: TypeScore,
		Probabilities: map[string]float64{
			"0": 0.0514, "1": 0.0978, "2": 0.7283, "3": 0.1225,
		},
		Legend:         map[string]string{"0": "not urgent", "1": "soon", "2": "blocking", "3": "critical"},
		XJevConfidence: ptrF(0.6769),
	}
	got, ok = score.EffectiveConfidence()
	if !ok {
		t.Fatal("score 有效置信度缺失")
	}
	if got < 0.6768 || got > 0.6770 {
		t.Errorf("score 有效置信度 = %v, want 0.6769（Jev 档位距离公式）", got)
	}
	// noul：端点给 p=0.8125（Laya 口径），本地一律 |2p−1|=0.625（Jev 口径）。
	noul := Answer{Type: TypeNoul, Noul: ptrF(0.8125), Confidence: ptrF(0.8125)}
	got, ok = noul.EffectiveConfidence()
	if !ok {
		t.Fatal("noul 有效置信度缺失")
	}
	if got < 0.6249 || got > 0.6251 {
		t.Errorf("noul 有效置信度 = %v, want 0.625（|2p−1|，不吃端点自算值）", got)
	}
	// 分布缺失 ⇒ 回落端点 confidence（总比没有强）。
	bare := Answer{Type: TypeChoice, Confidence: ptrF(0.7)}
	got, ok = bare.EffectiveConfidence()
	if !ok || got != 0.7 {
		t.Errorf("无分布时应回落端点 confidence: %v %v", got, ok)
	}
	// 两候选退化为 p_top−p_second。
	two := Answer{Type: TypeChoice, Probabilities: map[string]float64{"a": 0.78, "b": 0.22}}
	got, _ = two.EffectiveConfidence()
	if got < 0.5599 || got > 0.5601 {
		t.Errorf("两候选置信度 = %v, want 0.56", got)
	}
}

// ptrF 浮点指针助手。
func ptrF(v float64) *float64 { return &v }

// TestMockMode mock 模式（BQ_DECISION_MOCK=1）：不发网络请求、本地合成答案。
// 验的是**接线**（决策面装上了吗、出参形态对吗），**不是模型质量**。
func TestMockMode(t *testing.T) {
	t.Setenv(MockEnv, "1")
	// 端点故意指向不可达地址：mock 模式下不该发出任何请求。
	c, err := New(Config{BaseURL: "http://127.0.0.1:1", Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Decide(context.Background(), Request{
		State: "anything",
		Questions: map[string]Question{
			"route": {Type: TypeChoice, Criteria: map[string]string{"fault-diagnosis": "", "other": ""}},
			"plan":  {Type: TypeNoul},
			"risk":  {Type: TypeScore, Criteria: []string{"low", "mid", "high"}},
		},
	})
	if err != nil {
		t.Fatalf("mock 模式不应发网络请求: %v", err)
	}
	if res.Model != "mock" {
		t.Errorf("model = %q, want mock", res.Model)
	}
	if a, _ := res.Answer("route"); a.Choice != "fault-diagnosis" {
		t.Errorf("route 答案 = %q, want fault-diagnosis（mock 固定取确定性条目）", a.Choice)
	}
	if a, _ := res.Answer("plan"); a.Noul == nil || *a.Noul != 0.95 {
		t.Errorf("plan 答案 = %#v", a)
	}
	if a, _ := res.Answer("risk"); a.Score == nil {
		t.Errorf("risk 答案 = %#v", a)
	}
}

// TestMockModeOff mock 关闭时仍走真实端点（不可达 ⇒ 返错）。
func TestMockModeOff(t *testing.T) {
	t.Setenv(MockEnv, "0")
	c, _ := New(Config{BaseURL: "http://127.0.0.1:1", Timeout: 500 * time.Millisecond})
	if _, err := c.Decide(context.Background(), Request{
		State:     "x",
		Questions: map[string]Question{"a": {Type: TypeNoul}},
	}); err == nil {
		t.Fatal("mock 关闭时不可达端点应返错")
	}
}
