package runner

import (
	"context"
	"sync/atomic"

	"github.com/cloudwego/eino/compose"

	agentrun "github.com/oagentkit/agent/agentrun"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/model"

	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-runtime/agentloop"
	"github.com/yi-nology/goagent-runtime/chat"
	"github.com/yi-nology/goagent-runtime/trace"
)

// loopEventMapper agentloop 事件 → agentrun.Event 同形事件映射器（面2 主件，
// 批669）。实现 agentloop.Emitter；Publish 逐条翻译后经 onEvent 出口发出
// ——出口统一走 runner 的 wrapEvent（SSE/协议观测同一出口：reasoning-off
// 档的 reasoning 吞除、sideEffectObserver 的 tracker 喂给都在那里，映射器
// 不重复实现）。usage 片段走 usage 出口（llm.UsageRecord，归因从 Publish
// 的 ctx 反查——loop 的 emit ctx=运行 ctx，归因注入在 Run 主体已完成）。
//
// 映射表（上游事件面补全后齐平）：
//
//	agent.content_delta{kind=text}      → EventTextDelta{Text}
//	agent.content_delta{kind=reasoning} → EventReasoningDelta{Text}
//	agent.content_delta{kind=usage}     → usage 出口（不进事件词表）
//	agent.content_delta{kind=tool_call} → 不映射（SSE 消费面对 *_delta 只取
//	                                      Text；工具参数由收口前的请求事件
//	                                      完整携带）
//	agent.tool_call                     → EventToolCall{Tool,Args,CallID}
//	agent.tool_result                   → EventToolResult{Tool,Text,CallID}
//	agent.round_start/session_status    → 不映射（agentrun 词表无对位；SSE
//	                                      消费面的 round 由事件自计数）
type loopEventMapper struct {
	onEvent func(agentrun.Event)
	usage   func(llm.UsageRecord)
	calls   atomic.Int64 // 本环节第几次 LLM 调用（usage 事件序=调用序）
	// traceC Trace 读模型投影缝（批713，runtime v0.9.0 trace 包）。nil=不投影
	//（存量行为逐字不变）。喂入是纯读投影——不落库不改事件面，删掉不损失状态。
	traceC *trace.Collector
}

func newLoopEventMapper(onEvent func(agentrun.Event), usage func(llm.UsageRecord), traceC *trace.Collector) *loopEventMapper {
	return &loopEventMapper{onEvent: onEvent, usage: usage, traceC: traceC}
}

// Publish 实现 agentloop.Emitter。逐条翻译；未知 typ 静默跳过（词表开放集）。
// 恒返 nil：观测面失败不该中断循环（agentloop 的 OnEmitError 已有计数语义，
// 这里不需要第二份）。
func (m *loopEventMapper) Publish(ctx context.Context, sessionID, _ string, _ *uint64, typ string, _ string, payload map[string]any) error {
	if m == nil {
		return nil
	}
	m.feedTrace(sessionID, typ, payload)
	switch typ {
	case agentloop.EventContentDelta:
		kind, _ := payload["kind"].(string)
		switch kind {
		case chat.DeltaKindText:
			if text, ok := payload["text"].(string); ok {
				m.emit(agentrun.Event{Type: agentrun.EventTextDelta, Text: text})
			}
		case chat.DeltaKindReasoning:
			if text, ok := payload["text"].(string); ok {
				m.emit(agentrun.Event{Type: agentrun.EventReasoningDelta, Text: text})
			}
		case chat.DeltaKindUsage:
			m.publishUsage(ctx, payload)
		}
	case agentloop.EventToolCall:
		tool, _ := payload["tool"].(string)
		args, _ := payload["args"].(string)
		callID, _ := payload["call_id"].(string)
		m.emit(agentrun.Event{Type: agentrun.EventToolCall, Tool: tool, Args: args, CallID: callID})
	case agentloop.EventToolResult:
		tool, _ := payload["tool"].(string)
		content, _ := payload["content"].(string)
		callID, _ := payload["call_id"].(string)
		m.emit(agentrun.Event{Type: agentrun.EventToolResult, Tool: tool, Text: content, CallID: callID})
	}
	return nil
}

func (m *loopEventMapper) emit(ev agentrun.Event) {
	if m.onEvent != nil {
		m.onEvent(ev)
	}
}

// feedTrace agentloop 原始事件 → trace 读模型（批713）。
//
// 只投影 trace 认账的四类（round_start/tool_call/tool_result/session_status
// ——run_id 已由 agentloop 注进 payload，层级锚点齐）；content_delta 每 token
// 一条且 trace 不投影（Handle 的 switch 无对位），喂进去只白费锁。
//
// SessionID 取 InvocationBaseSession 逆运算：agentloop 侧键是 invocationScope
// （会话#环节），八问按**会话**查——多环节聚到同一 SessionTrace，各环节的
// run_id 切分成不同 Run（同会话执行不并发，到达序即执行序，trace 包同款前提）。
//
// 事件不带OccurredAt（agentloop 不出墙钟）——trace 侧零值回落 time.Now()，
// 投影时刻即观测时刻，读模型不伪造精确时序。
func (m *loopEventMapper) feedTrace(sessionID, typ string, payload map[string]any) {
	if m.traceC == nil || sessionID == "" {
		return
	}
	switch typ {
	case agentloop.EventRoundStart, agentloop.EventToolCall,
		agentloop.EventToolResult, agentloop.EventSessionState:
	default:
		return
	}
	m.traceC.Handle(eventbus.Event{
		SessionID: model.InvocationBaseSession(sessionID),
		Type:      typ,
		Payload:   payload,
	})
}

// publishUsage usage 片段 → llm.UsageRecord。归因缺失（旁路调用）静默跳过
// （与 agentrun 路径 cfg.OnUsage 的同款纪律）；轮次=本环节内单调 1 起。
func (m *loopEventMapper) publishUsage(ctx context.Context, payload map[string]any) {
	if m.usage == nil {
		return
	}
	um, _ := payload["usage"].(map[string]any)
	if um == nil {
		return
	}
	prompt, _ := um["prompt_tokens"].(int)
	completion, _ := um["completion_tokens"].(int)
	total, _ := um["total_tokens"].(int)
	att, ok := llm.AttributionFrom(ctx)
	if !ok || att.SessionID == "" {
		return // 无归因（旁路调用）：静默跳过
	}
	m.usage(llm.UsageRecord{
		SessionID: att.SessionID, CaseID: att.CaseID, StepID: att.StepID,
		Agent: att.Agent, Model: att.Model,
		PromptTokens:     prompt,
		CompletionTokens: completion,
		TotalTokens:      total,
		Iteration:        m.calls.Add(1),
	})
}

// loopAliasesFor agentrun 的 eino 别名表（compose.ToolAliasConfig）→ pipeline
// 别名表（AliasTools 入参形态）：键=规范名，值=别名列表，同形直转。
func loopAliasesFor(m map[string]compose.ToolAliasConfig) map[string][]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string][]string, len(m))
	for canonical, cfg := range m {
		out[canonical] = cfg.NameAliases
	}
	return out
}
