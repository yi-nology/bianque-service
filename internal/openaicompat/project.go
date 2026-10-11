package openaicompat

import (
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
)

// chunk chat.completion.chunk 帧（OpenAI SSE 形态；object 恒 chat.completion.chunk，
// 非流式补全对象复用同结构的 choice/delta/usage 子件）。
type chunk struct {
	ID      string   `json:"id"`
	Object  string   `json:"object"`
	Created int64    `json:"created"`
	Model   string   `json:"model"`
	Choices []choice `json:"choices"`
	Usage   *usage   `json:"usage,omitempty"`
}

type choice struct {
	Index        int    `json:"index"`
	Delta        delta  `json:"delta"`
	FinishReason string `json:"finish_reason,omitempty"` // 空=继续流；"stop"=收口
}

// delta 增量体。reasoning_content 是 DeepSeek 系扩展字段（OpenAI 兼容生态约定俗成：
// 思考流不进 content，客户端按需取用）。
type delta struct {
	Content          string `json:"content,omitempty"`
	ReasoningContent string `json:"reasoning_content,omitempty"`
}

type usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// Projector 事件 → chunk 帧投影器（批次二百八十二，对标 octop-harness protocols 层
// 「协议无关中间事件 + wrapper 只改写投影」纪律）：协议无关中间事件层=eventbus 词表
// （reasoning/text/tool_call/tool_result/llm_usage/turn_*），本层只做 OpenAI 帧投影，
// 不碰编排/会话语义。纯状态件：累计 llm_usage 到末帧、turn 终态收口判定。
type Projector struct {
	ID      string
	Model   string
	Created int64

	usage      usage
	finishSeen bool
	status     string // turn_ended 的终态名（succeeded/failed/…），Done 判定与收口映射用
	// contentEmitted 是否已投影过正文帧（终报兜底判定：一帧都没投影才补全文）。
	contentEmitted bool
}

// NewProjector 帧头三元组（id=chatcmpl-<session>、model=请求 model 原值、created=unix 秒）。
func NewProjector(id, model string, created int64) *Projector {
	return &Projector{ID: id, Model: model, Created: created}
}

// Project 单事件 → 0..n 帧。投影规则（钉测面）：
//   - reasoning_delta → delta.reasoning_content（思考流，DeepSeek 扩展字段）；
//   - text_delta / report_delta → delta.content（agent 中间答复与终报打字机同入正文
//     ——OpenAI 语义下 content 累积即 assistant 消息全文：过程叙述 + 定稿报告）；
//   - llm_usage → 只累加（OpenAI usage 惯例只在末帧，不逐次外发）；
//   - turn_ended → 只记状态（收口帧由 Finish 统一发，不在此处外发半截帧）。
func (p *Projector) Project(ev eventbus.Event) []chunk {
	switch ev.Type {
	case eventbus.EventReasoningDelta:
		if text := payloadText(ev.Payload, "text"); text != "" {
			return []chunk{p.frame(delta{ReasoningContent: text})}
		}
	case eventbus.EventTextDelta, eventbus.EventReportDelta:
		if text := payloadText(ev.Payload, "text"); text != "" {
			p.contentEmitted = true
			return []chunk{p.frame(delta{Content: text})}
		}
	case eventbus.EventLLMUsage:
		p.usage.PromptTokens += payloadInt(ev.Payload, "prompt_tokens")
		p.usage.CompletionTokens += payloadInt(ev.Payload, "completion_tokens")
		p.usage.TotalTokens += payloadInt(ev.Payload, "total_tokens")
	case eventbus.EventTurnEnded:
		p.finishSeen = true
		p.status = payloadText(ev.Payload, "status")
	}
	return nil
}

// Done turn 括号已关（EventTurnEnded 到达；恢复/panic 路径同样落 turn_ended，
// 只是 closed_by 不同——投影面一视同仁收口）。
func (p *Projector) Done() bool { return p.finishSeen }

// ContentEmitted 是否已投影过正文帧（终报兜底判定）。
func (p *Projector) ContentEmitted() bool { return p.contentEmitted }

// Status turn_ended 的终态名（成功收尾=succeeded）。
func (p *Projector) Status() string { return p.status }

// Finish 收口帧：finish_reason=stop + 末帧 usage（累计口径）。失败态也发 stop——
// OpenAI 词表无「失败」finish_reason（只有 stop/length/content_filter/tool_calls），
// 失败语义由调用方在正文末补一行状态说明（server 侧，投影器保持纯帧语义）。
func (p *Projector) Finish() chunk {
	u := p.usage
	c := p.frame(delta{})
	c.Choices[0].FinishReason = "stop"
	c.Usage = &u
	return c
}

func (p *Projector) frame(d delta) chunk {
	return chunk{
		ID:      p.ID,
		Object:  "chat.completion.chunk",
		Created: p.Created,
		Model:   p.Model,
		Choices: []choice{{Index: 0, Delta: d}},
	}
}

// payloadText payload 字符串取值（容错：缺键/非字符串=空串）。
func payloadText(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// payloadInt payload 整型取值（容错 float64/int64/int 三形态——JSON 往返与
// 字面量构造各有形态；非数值=0）。
func payloadInt(m map[string]any, key string) int {
	switch v := m[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	}
	return 0
}
