package runner

import (
	"context"
	"testing"

	agentrun "github.com/oagentkit/agent/agentrun"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

// TestLoopEventMapperPublish 映射表钉子（面2，批669）：content_delta 三类
// kind + 工具事件对的逐条翻译；usage 归因从 ctx 反查、无归因静默跳过。
func TestLoopEventMapperPublish(t *testing.T) {
	var events []agentrun.Event
	var records []llm.UsageRecord
	m := newLoopEventMapper(func(ev agentrun.Event) { events = append(events, ev) },
		func(r llm.UsageRecord) { records = append(records, r) }, nil)

	ctx := llm.WithAttribution(context.Background(), llm.Attribution{
		SessionID: "sess-m", CaseID: "case-m", Agent: "test/expert", Model: "mock-model",
	})

	// ① content_delta：text/reasoning → *_delta 事件。
	_ = m.Publish(ctx, "s", "", nil, "agent.content_delta", "info", map[string]any{
		"kind": "text", "text": "你",
	})
	_ = m.Publish(ctx, "s", "", nil, "agent.content_delta", "info", map[string]any{
		"kind": "reasoning", "text": "想想",
	})
	// ② usage 片段 → usage 出口（带归因）。
	_ = m.Publish(ctx, "s", "", nil, "agent.content_delta", "info", map[string]any{
		"kind": "usage",
		"usage": map[string]any{
			"prompt_tokens": 11, "completion_tokens": 7, "total_tokens": 18,
		},
	})
	// ③ tool_call / tool_result 映射。
	_ = m.Publish(ctx, "s", "", nil, "agent.tool_call", "info", map[string]any{
		"call_id": "c1", "tool": "echo", "args": `{"a":1}`,
	})
	_ = m.Publish(ctx, "s", "", nil, "agent.tool_result", "info", map[string]any{
		"call_id": "c1", "tool": "echo", "outcome": "applied", "content": "hi",
	})
	// ④ 未知 typ 静默跳过；tool_call 增量片段不映射（收口前请求事件已带全参）。
	_ = m.Publish(ctx, "s", "", nil, "agent.round_start", "info", map[string]any{"round": 1})
	_ = m.Publish(ctx, "s", "", nil, "agent.content_delta", "info", map[string]any{
		"kind": "tool_call", "tool_call": map[string]any{"index": 0},
	})

	if len(events) != 4 {
		t.Fatalf("应映射出 4 条事件，got %d (%+v)", len(events), events)
	}
	if events[0].Type != agentrun.EventTextDelta || events[0].Text != "你" {
		t.Fatalf("text 增量映射错: %+v", events[0])
	}
	if events[1].Type != agentrun.EventReasoningDelta || events[1].Text != "想想" {
		t.Fatalf("reasoning 增量映射错: %+v", events[1])
	}
	if events[2].Type != agentrun.EventToolCall || events[2].Tool != "echo" ||
		events[2].Args != `{"a":1}` || events[2].CallID != "c1" {
		t.Fatalf("tool_call 映射错: %+v", events[2])
	}
	if events[3].Type != agentrun.EventToolResult || events[3].Tool != "echo" ||
		events[3].Text != "hi" || events[3].CallID != "c1" {
		t.Fatalf("tool_result 映射错: %+v", events[3])
	}
	if len(records) != 1 {
		t.Fatalf("usage 应恰好 1 条，got %d", len(records))
	}
	r := records[0]
	if r.SessionID != "sess-m" || r.Agent != "test/expert" || r.Model != "mock-model" ||
		r.PromptTokens != 11 || r.CompletionTokens != 7 || r.TotalTokens != 18 || r.Iteration != 1 {
		t.Fatalf("usage 归因/计量映射错: %+v", r)
	}
}

// TestLoopEventMapperSkipsUsageWithoutAttribution 归因缺失（旁路调用）静默跳过
// ——与 agentrun 路径 cfg.OnUsage 同纪律。
func TestLoopEventMapperSkipsUsageWithoutAttribution(t *testing.T) {
	var records int
	m := newLoopEventMapper(nil, func(llm.UsageRecord) { records++ }, nil)
	_ = m.Publish(context.Background(), "s", "", nil, "agent.content_delta", "info", map[string]any{
		"kind":  "usage",
		"usage": map[string]any{"prompt_tokens": 1, "completion_tokens": 2, "total_tokens": 3},
	})
	if records != 0 {
		t.Fatalf("无归因不得落 usage 记录，got %d", records)
	}
}
