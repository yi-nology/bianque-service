// Package decision 是「决策模型」客户端——System One 协议（POST /v1/systemone）。
//
// 为什么独立成一个包而不是塞进 internal/llm：决策模型（Jev / Laya / Kev /
// Clef / CLM）**不是 chat 模型**——它们不生成散文、不接受 messages、不走
// eino 的 BaseChatModel 链。它们只做三件事：
//
//	choice  从请求给定的候选集里选一个（概率分布 + 校准置信度）
//	score   在有序档位上给分（0-indexed 档位索引 + 概率分布 + legend）
//	noul    是/否（概率 + 置信度取 |2p−1|）
//
// 形态是「state + 若干 typed questions → 逐题答案」：**一个前向 pass 回答所有
// 问题**，题目在推理时给（开放词表，不烤进权重）。这是它相对 LLM 的核心优势：
// 快、便宜、输出可判读、置信度可校准。
//
// 协议单源：TypeSafe 托管的 Jev 与自托管的 Laya（pip install "laya[serve]"，
// laya-serve 默认 :8000）**同协议同载荷**，Laya 官方明言「answer payload is
// already schema-identical to what Jev returns」。故本包只实现一套协议，
// 换端点即换模型：
//
//	Jev 托管   base_url=https://<host>        api_key=TYPESAFE_API_KEY
//	Laya 自托管 base_url=http://127.0.0.1:8000 api_key=（可空，服务端未开 key 时）
//
// 三个原语的自带面（choice/score/noul）在本包内建模为 Question/Answer；
// 调用方按需组题，不在本包硬编码任何业务问法。
//
// 纪律：
//   - **本包是叶子**：零内部导入、零外部依赖（只用 stdlib）。conf 与装配层
//     负责把配置映射成 Config——决策面不得反向依赖编排层。
//   - **不吞错**：端点不可用/超时/协议不符一律返错，由调用方决定回落策略
//     （fail-open 是调用方的义务，不是本包的隐式行为）。
package decision

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// QuestionType 题型（System One 三原语）。
type QuestionType string

const (
	// TypeChoice 选择题：候选集在请求里给（开放词表），返回所选项 + 概率分布 + 置信度。
	TypeChoice QuestionType = "choice"
	// TypeScore 评分题：有序档位在请求里给，返回档位索引（0-indexed）+ 概率分布 + legend。
	TypeScore QuestionType = "score"
	// TypeNoul 是否题：无候选集，返回概率（是/否）+ 由 |2p−1| 导出的置信度。
	TypeNoul QuestionType = "noul"
)

// Valid 题型是否合法（请求组题时校验；非法题型服务端会拒，早失败更省一次往返）。
func (t QuestionType) Valid() bool {
	switch t {
	case TypeChoice, TypeScore, TypeNoul:
		return true
	}
	return false
}

// Question 单题。Criteria 的形态随题型而变：
//
//	choice → map[string]string{候选名: 判定说明}（说明可省）
//	score  → []string{档位描述}（有序，0-indexed）
//	noul   → nil
type Question struct {
	Type         QuestionType `json:"type"`
	Instructions string       `json:"instructions,omitempty"`
	Criteria     any          `json:"criteria,omitempty"`
	// MinConfidence 本题独立门槛（0-1）：低于门槛即弃答（Jev/Laya 支持逐题门槛，
	// 本包透传；调用方若用服务端门槛就别再设这里的值）。
	MinConfidence *float64 `json:"min_confidence,omitempty"`
}

// Request 一次决策请求（POST /v1/systemone 的请求体）。
//
// State 是待判定的状态：string 或结构化对象（两种都被协议接受）。
// Questions 是本次要问的所有题——**一次前向 pass 全答**，这是决策模型的主卖点。
type Request struct {
	State     any                 `json:"state"`
	Questions map[string]Question `json:"questions"`
	// Model 指定检查点/模型（留空=服务端按语言与任务自选；Laya 侧可给
	// english/multilingual/typed-decisions，Jev 侧可给 jev-* 等）。
	Model string `json:"model,omitempty"`
	// MinConfidence 请求级门槛（0-1），逐题门槛之外的兜底。
	MinConfidence *float64 `json:"min_confidence,omitempty"`
	// Task 任务标签（协议可选字段，透传）。
	Task string `json:"task,omitempty"`
	// Lang 语言提示（协议可选字段，透传）。
	Lang string `json:"lang,omitempty"`
	// MaxLen 输入截断上限（协议可选字段，透传）。
	MaxLen int `json:"max_len,omitempty"`
}

// Answer 单题答案。
type Answer struct {
	Type QuestionType `json:"type"`
	// Choice 选择题所选项（标签原文）。
	Choice string `json:"choice,omitempty"`
	// Noul 是否题的概率（true 的概率）。
	Noul *float64 `json:"noul,omitempty"`
	// Score 评分题的档位索引（0-indexed；5 档时 3.87 落在档位 3 与 4 之间）。
	Score *float64 `json:"score,omitempty"`
	// Confidence 端点自算的置信度。**后端口径不一**（Laya 的 choice 置信度与
	// Jev 口径不同；Laya 的 noul 直接给 p，而 Jev 口径是 |2p−1|）⇒ 判定面
	// 一律走 EffectiveConfidence（本地按 Jev 公开公式算），此字段只作原值留档。
	Confidence *float64 `json:"confidence,omitempty"`
	// AnswerConfidence 所选答案的概率（Laya 专有字段；Jev 侧无此键）。
	AnswerConfidence *float64 `json:"answer_confidence,omitempty"`
	// XJevConfidence 端点算好的 Jev 口径置信度（Laya 专有：与本包本地算法同值，
	// 留作对拍基准——本地算法算出的值应与它一致）。
	XJevConfidence *float64 `json:"x_jev_confidence,omitempty"`
	// Action 动作概率（Laya 专有）。
	Action *ActionInfo `json:"action,omitempty"`
	// Probabilities 概率分布（choice：候选→概率；score：档位索引→概率）。
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
	// Legend 评分题的档位表（索引→档位描述）。
	//
	// **形状以真机为准**：官方文档的样例里 legend 写作数组，但真机 Laya 返回的是
	// 对象（{"0":"not urgent",...}）——数组形态解析会直接失败（实测）。
	// 对象形态同时兼容两种语义（索引→档位），故取对象。
	Legend map[string]string `json:"legend,omitempty"`
}

// ActionInfo 动作概率（Laya 专有）。
type ActionInfo struct {
	ActProbability float64 `json:"act_probability"`
}

// EffectiveConfidence 有效置信度——**判定面的单一口径**。
//
// 为什么不直接用端点给的 confidence：**两个后端给法不同**（真机实测 2026-10-22）：
//
//	Laya  choice  confidence=0.9013（自有公式）而 x_jev_confidence=0.9712（Jev 口径）
//	Laya  noul    confidence=0.8125（直接给 p）
//	Jev    noul    按 Jev 口径给 |2p−1|
//
// 同一门槛（如 0.6）在两个后端上含义会漂移 ⇒ 口径**必须在我方**：按 Jev 公开公式
// 从概率分布本地计算，分布缺失时才回落端点给的 confidence。
//
// 公式（Jev 公开口径，与 Laya 的 x_jev_confidence 逐位一致——实测交叉验证：
// choice 3 选 1、p_top=0.9808 ⇒ (3×0.9808−1)/2 = 0.9712；score 4 档 ⇒ 0.6769）：
//
//	choice  confidence = (N·p_top − 1) / (N − 1)
//	          （N=候选数；均匀分布时 0、单点全占时 1；两候选时退化为 p_top−p_second）
//	score   confidence = max(0, 1 − Σᵢ pᵢ·|i − m| / MAD)
//	          （m=最可能档位，档位并列取更小者；MAD=(1/N)·Σᵢ|i−(N−1)/2|）
//	noul    confidence = |2p − 1|（越接近 0.5 越不确信）
func (a Answer) EffectiveConfidence() (float64, bool) {
	if a.Type == TypeNoul {
		if a.Noul == nil {
			return 0, false
		}
		p := *a.Noul
		d := 2*p - 1
		if d < 0 {
			d = -d
		}
		return d, true
	}
	if len(a.Probabilities) > 0 {
		switch a.Type {
		case TypeChoice:
			if c, ok := choiceConfidence(a.Probabilities); ok {
				return c, true
			}
		case TypeScore:
			if c, ok := scoreConfidence(a.Probabilities); ok {
				return c, true
			}
		}
	}
	// 分布缺失（或题型不适用）⇒ 回落端点自算值（口径可能与本地不同，但总比没有强）。
	if a.Confidence != nil {
		return *a.Confidence, true
	}
	return 0, false
}

// choiceConfidence 选择题的 Jev 口径置信度：(N·p_top − 1)/(N − 1)。
func choiceConfidence(probs map[string]float64) (float64, bool) {
	n := len(probs)
	if n == 0 {
		return 0, false
	}
	pTop := 0.0
	for _, p := range probs {
		if p > pTop {
			pTop = p
		}
	}
	if n == 1 {
		return 1, true
	}
	c := (float64(n)*pTop - 1) / float64(n-1)
	if c < 0 {
		c = 0
	}
	if c > 1 {
		c = 1
	}
	return c, true
}

// scoreConfidence 评分题的 Jev 口径置信度：max(0, 1 − Σ pᵢ·|i−m| / MAD)。
// 档位索引取概率分布的键（"0"/"1"/…，非数字键跳过）。
func scoreConfidence(probs map[string]float64) (float64, bool) {
	idx := make(map[int]float64, len(probs))
	for k, p := range probs {
		i, err := strconv.Atoi(k)
		if err != nil {
			continue
		}
		idx[i] = p
	}
	n := len(idx)
	if n == 0 {
		return 0, false
	}
	// m = 最可能档位（并列取更小索引）；档位须连续 0..N-1 才适用该公式。
	keys := make([]int, 0, n)
	for i := range idx {
		keys = append(keys, i)
	}
	sort.Ints(keys)
	for i, k := range keys {
		if k != i {
			return 0, false // 档位不连续 ⇒ 公式不适用，回落端点值
		}
	}
	m := keys[0]
	for _, k := range keys {
		if idx[k] > idx[m] {
			m = k
		}
	}
	mad := 0.0
	for _, k := range keys {
		mad += float64(absInt(k - (n-1)/2))
	}
	mad /= float64(n)
	if mad == 0 {
		return 0, false
	}
	dist := 0.0
	for _, k := range keys {
		dist += idx[k] * float64(absInt(k-m))
	}
	c := 1 - dist/mad
	if c < 0 {
		c = 0
	}
	if c > 1 {
		c = 1
	}
	return c, true
}

// absInt 绝对值（避免为一个小函数引 math）。
func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// Result 一次决策的结果（POST /v1/systemone 的响应体）。
type Result struct {
	// Model 实际应答的模型（服务端可能自选；Laya 侧会是检查点名）。
	Model string `json:"model,omitempty"`
	// Answers 逐题答案，键为请求里的题名。
	Answers map[string]Answer `json:"answers"`
	// Usage token 计量（决策模型常 output=0：它不生成文本）。
	Usage Usage `json:"usage"`
}

// Usage token 计量。
type Usage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

// Answer 取单题答案（不存在时 ok=false）。
func (r *Result) Answer(name string) (Answer, bool) {
	if r == nil {
		return Answer{}, false
	}
	a, ok := r.Answers[name]
	return a, ok
}

// ErrNotConfigured 决策面未配置（base_url 缺省等）。调用方据此走回落路径，
// 不应当作端点故障告警。
var ErrNotConfigured = errors.New("decision: 未配置（base_url 为空）")

// APIError 端点返回的非 2xx。保留状态码与响应体片段（截断）便于排障。
type APIError struct {
	Status  int
	Body    string
	Model   string
	Message string
}

func (e *APIError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = strings.TrimSpace(e.Body)
	}
	if len(msg) > 300 {
		msg = msg[:300] + "…"
	}
	if msg == "" {
		return fmt.Sprintf("decision: 端点返回 HTTP %d", e.Status)
	}
	return fmt.Sprintf("decision: 端点返回 HTTP %d: %s", e.Status, msg)
}

// Config 客户端配置（由装配层从 conf 映射而来；本包不读环境变量、不读文件）。
type Config struct {
	// BaseURL 端点根地址（不含 /v1/systemone）。空=未配置。
	BaseURL string
	// APIKey 密钥（Jev 托管必填；Laya 自托管若服务端未开 LAYA_API_KEY 可空）。
	// 只在内存里，不落盘、不回显。
	APIKey string
	// Model 默认模型/检查点名（留空=服务端自选）。
	Model string
	// Timeout 单次请求超时（0=默认 10s）。决策模型本就快，超时给小了会误杀。
	Timeout time.Duration
	// HTTPClient 自定义客户端（测试注入 / 连接池复用）。留空=内部默认。
	HTTPClient *http.Client
}

// DefaultTimeout 缺省超时。决策模型单次调用是毫秒级（本地 Laya 33ms/题），
// 10s 给端点冷启动（首次加载检查点可能数十秒）与网络抖动留余量。
const DefaultTimeout = 10 * time.Second

// Client 决策模型客户端。并发安全（http.Client 自身并发安全，本包无共享可变态）。
type Client struct {
	baseURL string
	apiKey  string
	model   string
	http    *http.Client
}

// New 按配置建客户端。base_url 为空 ⇒ 返回 ErrNotConfigured（调用方据此跳过
// 决策面，走原有路径——不静默降级成"配了但不生效"）。
func New(cfg Config) (*Client, error) {
	base := strings.TrimSpace(cfg.BaseURL)
	if base == "" {
		return nil, ErrNotConfigured
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: timeout}
	}
	return &Client{
		baseURL: strings.TrimRight(base, "/"),
		apiKey:  strings.TrimSpace(cfg.APIKey),
		model:   strings.TrimSpace(cfg.Model),
		http:    hc,
	}, nil
}

// Path 系统一协议端点路径（相对 BaseURL）。
const Path = "/v1/systemone"

// BaseURL 端点根地址（脱敏语义：不含密钥）。
func (c *Client) BaseURL() string { return c.baseURL }

// Model 默认模型名（可能为空=服务端自选）。
func (c *Client) Model() string { return c.model }

// Decide 发一次决策请求。
//
// 失败语义（**一律返错，不静默吞**）：端点不可达 / 超时 / 非 2xx / 响应体不合法
// ⇒ 返回 error，调用方决定回落。已应答但某题缺答案不返错——那属于"模型没答"
// （由调用方按题名取答案 + 置信度门槛处理）。
func (c *Client) Decide(ctx context.Context, req Request) (*Result, error) {
	if c == nil {
		return nil, ErrNotConfigured
	}
	if len(req.Questions) == 0 {
		return nil, errors.New("decision: 请求没有题目（questions 为空）")
	}
	for name, q := range req.Questions {
		if !q.Type.Valid() {
			return nil, fmt.Errorf("decision: 题目 %q 题型非法: %q", name, q.Type)
		}
	}
	if mockEnabled() {
		// mock 模式：不发网络请求，本地合成答案（验接线用）。
		return &Result{Model: "mock", Answers: mockAnswers(req), Usage: Usage{InputTokens: 32}}, nil
	}
	body := req
	if body.Model == "" {
		body.Model = c.model
	}
	buf, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("decision: 请求序列化失败: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+Path, bytes.NewReader(buf))
	if err != nil {
		return nil, fmt.Errorf("decision: 请求构造失败: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.http.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("decision: 端点调用失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("decision: 响应读取失败: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &APIError{Status: resp.StatusCode, Body: string(raw)}
	}
	var out Result
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decision: 响应解析失败: %w", err)
	}
	return &out, nil
}

// Warmup 预热端点（加载检查点）。
//
// 为什么需要：决策端点的**首次**调用要加载检查点（自托管 Laya 实测首条请求几十秒），
// 不预热则首个用户请求必然撞超时上限 ⇒ 表现为「配了决策模型但路由一点没变」的
// 静默假生效。预热是**尽力而为**：失败只返错误，由调用方决定记不记警——真正的
// 失败会在真调用时照常暴露。
//
// 用最小题（一个 noul）打一发即可：不消耗推理预算的幻觉风险，纯粹等端点就绪。
func (c *Client) Warmup(ctx context.Context) error {
	_, err := c.Decide(ctx, Request{
		State: "warmup probe",
		Questions: map[string]Question{
			"ping": {Type: TypeNoul, Instructions: "Is this a warmup probe?"},
		},
	})
	return err
}

// MockEnv 开关：置 "1" 时客户端**不发网络请求**，本地合成固定答案。
//
// 用途与边界（与 llm 的 BQ_LLM_MOCK 同款纪律）：mock 验的是**接线**（决策面
// 装上了吗？快路径真会接管吗？出参形态对吗？），**不是模型质量**——决策质量由
// 真机用例（build tag decision_live）背书。别拿 mock 的准确率说事。
const MockEnv = "BQ_DECISION_MOCK"

// mockEnabled mock 模式是否开启。
func mockEnabled() bool {
	v := strings.TrimSpace(os.Getenv(MockEnv))
	return v == "1" || strings.EqualFold(v, "true")
}

// mockAnswers 本地合成答案：choice 取候选集首个（题名为 route 时优先取
// "fault-diagnosis"——种子路由表里的确定性条目，让 e2e 断言稳定）；
// score 给中间档；noul 给 0.95。
func mockAnswers(req Request) map[string]Answer {
	out := make(map[string]Answer, len(req.Questions))
	for name, q := range req.Questions {
		switch q.Type {
		case TypeChoice:
			pick := firstCandidate(q.Criteria)
			if name == "route" {
				if _, ok := q.Criteria.(map[string]string)["fault-diagnosis"]; ok {
					pick = "fault-diagnosis"
				}
			}
			probs := map[string]float64{}
			if pick != "" {
				probs[pick] = 1.0
			}
			conf := 1.0
			out[name] = Answer{Type: TypeChoice, Choice: pick, Confidence: &conf, Probabilities: probs}
		case TypeScore:
			levels, _ := q.Criteria.([]string)
			mid := float64(len(levels) / 2)
			probs := map[string]float64{}
			for i := range levels {
				probs[strconv.Itoa(i)] = 0.0
			}
			conf := 0.6
			out[name] = Answer{Type: TypeScore, Score: &mid, Confidence: &conf, Probabilities: probs}
		case TypeNoul:
			p := 0.95
			out[name] = Answer{Type: TypeNoul, Noul: &p, Confidence: &p}
		}
	}
	return out
}

// firstCandidate 取候选集首个标签（choice 的 criteria 是 map[string]string；
// 判据可省，故按 map 键序取首个稳定项）。
func firstCandidate(criteria any) string {
	m, ok := criteria.(map[string]string)
	if !ok {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		return ""
	}
	return keys[0]
}
