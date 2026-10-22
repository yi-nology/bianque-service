// Package decisionx 提供「决策模型」MCP server（1 个工具：decide）。
//
// 决策模型 = System One 协议的**非自回归决策模型**（Jev 托管 / Laya 自托管 /
// Kev / Clef / CLM 等）。它们不是 chat 模型：不生成散文、不接 messages，
// 只对「state + 若干 typed questions」做三原语判定——
//
//	choice  从请求给的候选集里选一个（概率分布 + 校准置信度）
//	score   在有序档位上给分（0-indexed 档位 + 概率分布 + legend）
//	noul    是/否（概率 + |2p−1| 导出的置信度）
//
// 一条 state 一次前向 pass 答完所有题——这是它相对 LLM 的核心优势：快、便宜、
// 输出可判读、置信度可校准。适合**分诊/归类/门控**这类"要判定不要作文"的活。
//
// 与本仓既有面的分工：ask-ops 采事实（主机/进程/日志），本面出**判定**。
// 两者可串：先采事实（state 成形），再问决策模型（给候选集 + 判据）。
//
// 配置（环境变量，工具面是独立进程，经 conf mcp.servers.<name>.env 注入）：
//
//	BQ_DECISION_BASE_URL  端点根（不含 /v1/systemone）。缺省=未配置，工具如实报错。
//	BQ_DECISION_API_KEY   密钥（可选；Laya 自托管未开 LAYA_API_KEY 时可空）。
//	BQ_DECISION_MODEL     默认模型/检查点名（可选，空=服务端自选）。
//	BQ_DECISION_TIMEOUT   单次超时（可选，缺省 10s）。
//
// stdout 纯净铁律同全仓：日志只进 stderr。
package decisionx

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"strings"
	"sync"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/decision"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// 环境变量名（工具面独立进程，配置经平台注入子进程 env）。
const (
	envBaseURL = "BQ_DECISION_BASE_URL"
	envAPIKey  = "BQ_DECISION_API_KEY"
	envModel   = "BQ_DECISION_MODEL"
	envTimeout = "BQ_DECISION_TIMEOUT"
)

// toolDesc 工具描述（触发面；改动须同步 inventory_test.go 的 goldenDescFingerprints）。
const toolDesc = "Ask a decision model (Jev / Laya / Kev / Clef - System One protocol, non-autoregressive) to " +
	"answer typed questions about a state in ONE forward pass. Returns per-question answers with probability " +
	"distributions and calibrated confidence (choice/score) or a yes-probability (noul). Args: state - required, " +
	"the text or JSON object to decide about; questions - required, JSON object of typed questions, e.g. " +
	`{"severity":{"type":"choice","instructions":"How severe?","criteria":{"low":"benign","high":"destructive"}},` +
	`"urgent":{"type":"noul","instructions":"Is the user threatening to leave?"},` +
	`"risk":{"type":"score","instructions":"How risky?","criteria":["benign","low","moderate","high"]}}` +
	" - use exactly one of choice (criteria = map label->criterion), score (criteria = ordered level list) or " +
	"noul (no criteria); min_confidence - optional 0-1, questions answered below it are listed under " +
	"'uncertain' (treat those as undecided); model - optional model/checkpoint name override; task - optional task " +
	"label. Read-only: it only asks the model, it never mutates the state."

// Register 注册工具面。
func Register(r *serverkit.Registrar) {
	r.Add(mcp.NewTool("decide",
		serverkit.ReadOnly(),
		mcp.WithDescription(toolDesc),
		mcp.WithString("state", mcp.Required(),
			mcp.Description("the text or JSON object to decide about (e.g. an alert, a ticket, a log excerpt)")),
		mcp.WithString("questions", mcp.Required(),
			mcp.Description("JSON object of typed questions (choice/score/noul) - see tool description for the schema")),
		mcp.WithNumber("min_confidence", mcp.Description("optional 0-1 threshold; answers below it are reported as uncertain")),
		mcp.WithString("model", mcp.Description("optional model/checkpoint name override (e.g. multilingual)")),
		mcp.WithString("task", mcp.Description("optional task label passed through to the model")),
	), makeDecideHandler())
}

// clientFor 从环境变量建客户端。进程内缓存（env 固定不变；http.Client 复用连接池）。
var (
	clientOnce sync.Once
	clientVal  *decision.Client
	clientErr  error
)

func client() (*decision.Client, error) {
	clientOnce.Do(func() {
		base := strings.TrimSpace(os.Getenv(envBaseURL))
		if base == "" {
			clientErr = fmt.Errorf("未配置决策模型端点（%s 未设置）", envBaseURL)
			return
		}
		timeout := decision.DefaultTimeout
		if v := strings.TrimSpace(os.Getenv(envTimeout)); v != "" {
			if d, err := time.ParseDuration(v); err == nil && d > 0 {
				timeout = d
			}
		}
		clientVal, clientErr = decision.New(decision.Config{
			BaseURL: base,
			APIKey:  strings.TrimSpace(os.Getenv(envAPIKey)),
			Model:   strings.TrimSpace(os.Getenv(envModel)),
			Timeout: timeout,
		})
	})
	return clientVal, clientErr
}

// Configured 自检用：端点是否已配置（**只报"配了"，不报"通"**——端点可达性与
// 密钥可用性要真调用才知道，端口通 ≠ 凭证可用）。
func Configured() (bool, string) {
	base := strings.TrimSpace(os.Getenv(envBaseURL))
	if base == "" {
		return false, "未配置（" + envBaseURL + " 未设置）"
	}
	model := strings.TrimSpace(os.Getenv(envModel))
	key := "未设置"
	if strings.TrimSpace(os.Getenv(envAPIKey)) != "" {
		key = "已设置"
	}
	return true, fmt.Sprintf("base_url=%s model=%s api_key=%s", base, orNone(model), key)
}

func orNone(s string) string {
	if s == "" {
		return "(服务端自选)"
	}
	return s
}

// rawQuestion questions 参数的原始形态（criteria 按题型解码）。
type rawQuestion struct {
	Type         string          `json:"type"`
	Instructions string          `json:"instructions"`
	Criteria     json.RawMessage `json:"criteria"`
}

// parseQuestions 把 questions JSON 解成协议题型。criteria 的形态随题型而变：
// choice = {标签: 判据}（判据可省），score = 有序档位数组，noul = 无。
func parseQuestions(raw string) (map[string]decision.Question, error) {
	var raws map[string]rawQuestion
	if err := json.Unmarshal([]byte(raw), &raws); err != nil {
		return nil, fmt.Errorf("questions 不是合法 JSON 对象: %w", err)
	}
	if len(raws) == 0 {
		return nil, fmt.Errorf("questions 为空（至少要有一题）")
	}
	out := make(map[string]decision.Question, len(raws))
	for name, rq := range raws {
		q := decision.Question{Type: decision.QuestionType(strings.ToLower(strings.TrimSpace(rq.Type))), Instructions: rq.Instructions}
		switch q.Type {
		case decision.TypeChoice:
			// 判据可省（只给候选名），也可给 {标签: 判据}。
			var m map[string]json.RawMessage
			if len(rq.Criteria) > 0 {
				if err := json.Unmarshal(rq.Criteria, &m); err != nil {
					return nil, fmt.Errorf("题目 %q 的 choice criteria 必须是 {标签: 判据} 对象: %w", name, err)
				}
			}
			criteria := make(map[string]string, len(m))
			for label, v := range m {
				var desc string
				if err := json.Unmarshal(v, &desc); err != nil {
					// 判据位给了非字符串（null/数字/对象）——按"无判据"处理，不让
					// 一个装饰性字段把整次决策打断。
					desc = ""
				}
				criteria[label] = desc
			}
			q.Criteria = criteria
		case decision.TypeScore:
			var levels []string
			if len(rq.Criteria) > 0 {
				if err := json.Unmarshal(rq.Criteria, &levels); err != nil {
					return nil, fmt.Errorf("题目 %q 的 score criteria 必须是有序档位数组: %w", name, err)
				}
			}
			q.Criteria = levels
		case decision.TypeNoul:
			// 无候选项。
		default:
			return nil, fmt.Errorf("题目 %q 题型非法: %q（choice|score|noul）", name, rq.Type)
		}
		out[name] = q
	}
	return out, nil
}

// parseState state 参数：JSON 对象则按对象传，否则按原文传。
func parseState(raw string) any {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "{") {
		var obj map[string]any
		if err := json.Unmarshal([]byte(trimmed), &obj); err == nil {
			return obj
		}
	}
	return raw
}

// decideOutput 工具出参（structuredContent）。
type decideOutput struct {
	Model string `json:"model,omitempty"`
	// Answers 逐题答案。
	Answers map[string]decision.Answer `json:"answers"`
	// Usage token 计量（决策模型 output 常为 0：它不生成文本）。
	Usage decision.Usage `json:"usage"`
	// MinConfidence 本次门槛（回显，供消费方对齐口径）。
	MinConfidence float64 `json:"min_confidence,omitempty"`
	// Uncertain 低于门槛的题名——**消费方必须把它当"未决"处理**（判读口径：
	// 置信度衡量分布集中度，不保证结论正确；低置信=模型的分布没收敛，不是答案）。
	Uncertain []string `json:"uncertain,omitempty"`
}

// makeDecideHandler 决策工具 handler。
func makeDecideHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		state, err := req.RequireString("state")
		if err != nil {
			return serverkit.Structured(map[string]string{"error": err.Error()}), nil
		}
		rawQ, err := req.RequireString("questions")
		if err != nil {
			return serverkit.Structured(map[string]string{"error": err.Error()}), nil
		}
		questions, err := parseQuestions(rawQ)
		if err != nil {
			return serverkit.Structured(map[string]string{"error": err.Error()}), nil
		}
		cl, err := client()
		if err != nil {
			return serverkit.Structured(map[string]string{"error": err.Error()}), nil
		}
		dreq := decision.Request{
			State:     parseState(state),
			Questions: questions,
			Task:      req.GetString("task", ""),
		}
		if m := req.GetString("model", ""); m != "" {
			dreq.Model = m
		}
		threshold := 0.0
		if mc := req.GetFloat("min_confidence", 0); mc > 0 && mc <= 1 {
			threshold = mc
			th := mc
			dreq.MinConfidence = &th
		}
		res, err := cl.Decide(ctx, dreq)
		if err != nil {
			return serverkit.Structured(map[string]string{"error": err.Error()}), nil
		}
		out := decideOutput{
			Model:         res.Model,
			Answers:       res.Answers,
			Usage:         res.Usage,
			MinConfidence: threshold,
		}
		if threshold > 0 {
			for name, a := range res.Answers {
				conf, has := a.EffectiveConfidence()
				if !has || conf < threshold {
					out.Uncertain = append(out.Uncertain, name)
				}
			}
			// 排序：稳定输出（便于消费方 diff 与留痕比对）。
			sortStrings(out.Uncertain)
		}
		return serverkit.Structured(out), nil
	}
}

// sortStrings 小排序（避免为此引排序包）。
func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}
