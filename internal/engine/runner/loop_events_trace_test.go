// loop_events_trace_test.go —— mapper → trace 读模型投影钉（批713）。
package runner

import (
	"context"
	"testing"

	agentrun "github.com/oagentkit/agent/agentrun"

	"git.enjoye.top/enjoydream/bianque/internal/llm"

	"github.com/yi-nology/goagent-runtime/agentloop"
	"github.com/yi-nology/goagent-runtime/trace"
)

// TestLoopFeedsTraceProjection 四类事件投影 + 高频 content_delta 排除 +
// invocationScope→会话逆运算（多环节聚合同一 SessionTrace）。
func TestLoopFeedsTraceProjection(t *testing.T) {
	c := trace.NewCollector()
	m := newLoopEventMapper(func(agentrun.Event) {}, func(llm.UsageRecord) {}, c)

	// 环节级键（会话#step:环节号，InvocationScopeSep 实锤格式）：投影必须
	// 逆运算回会话级——八问按会话查。
	scope := "sess-t1#step:3"
	// round_start（带 run_id + round）→ Turn 计数。
	m.Publish(context.Background(), scope, "", nil, agentloop.EventRoundStart, "info", map[string]any{
		"run_id": "run-1", "round": 1,
	})
	// tool_call / tool_result 按 call_id 配对 → 最慢工具可算。
	m.Publish(context.Background(), scope, "", nil, agentloop.EventToolCall, "info", map[string]any{
		"run_id": "run-1", "call_id": "c1", "tool": "exec",
	})
	m.Publish(context.Background(), scope, "", nil, agentloop.EventToolResult, "info", map[string]any{
		"run_id": "run-1", "call_id": "c1", "outcome": "applied", "bytes": 42,
	})
	// session_status failed → Failures / TerminalFailure 可答。
	m.Publish(context.Background(), scope, "", nil, agentloop.EventSessionState, "info", map[string]any{
		"run_id": "run-1", "status": "failed", "error": "boom",
	})

	st, ok := c.Session("sess-t1") // 会话级键命中（#3 已剥）
	if !ok {
		t.Fatal("Session(sess-t1) 未命中——invocationScope 逆运算失败")
	}
	if got := c.RunCount("sess-t1"); got != 1 {
		t.Fatalf("RunCount=%d want 1", got)
	}
	if len(st.Runs) != 1 {
		t.Fatalf("Runs=%d want 1", len(st.Runs))
	}
	run := st.Runs[0]
	if run.Status != "failed" || run.Error != "boom" {
		t.Fatalf("status=%q error=%q want failed/boom", run.Status, run.Error)
	}
	// FailedRound = 已观测轮数 + 1（上游契约）：观测到 1 个 round_start =
	// 第 1 次模型调用成功起轮，失败发生在第 2 次模型调用（未起轮）。
	if run.FailedRound != 2 {
		t.Fatalf("FailedRound=%d want 2（已观测 1 轮+1，失败在第 2 次模型调用）", run.FailedRound)
	}
	if len(run.Turns) != 1 || len(run.Turns[0].ToolCalls) != 1 {
		t.Fatalf("Turns=%d ToolCalls=%d want 1/1", len(run.Turns), len(run.Turns[0].ToolCalls))
	}
	tc := run.Turns[0].ToolCalls[0]
	if tc.Tool != "exec" || tc.Outcome != "applied" || tc.Bytes != 42 {
		t.Fatalf("toolcall=%+v want exec/applied/42", tc)
	}
	if tc.EndedAt.IsZero() {
		t.Fatal("EndedAt 未收口（tool_result 到达应配对）")
	}
	if fails := c.Failures("sess-t1"); len(fails) != 1 {
		t.Fatalf("Failures=%d want 1", len(fails))
	}
	if tf, ok := c.TerminalFailure("sess-t1"); !ok || tf != "boom" {
		t.Fatalf("TerminalFailure=%q ok=%v want boom", tf, ok)
	}
}

// TestLoopTraceSkipsContentDelta 高频 content_delta 不进投影——每 token 一条，
// 喂进去只白费锁且 trace 不投影它（Handle 的 switch 无对位）。
func TestLoopTraceSkipsContentDelta(t *testing.T) {
	c := trace.NewCollector()
	m := newLoopEventMapper(func(agentrun.Event) {}, nil, c)
	for i := 0; i < 100; i++ {
		m.Publish(context.Background(), "sess-delta", "", nil, agentloop.EventContentDelta, "info", map[string]any{
			"run_id": "r", "kind": "text", "text": "x",
		})
	}
	if _, ok := c.Session("sess-delta"); ok {
		t.Fatal("content_delta 不该创建 Session 投影")
	}
}

// TestLoopTraceNilCollector nil=不投影（直构单测/极简装配存量行为逐字不变）。
func TestLoopTraceNilCollector(t *testing.T) {
	m := newLoopEventMapper(func(agentrun.Event) {}, nil, nil)
	// 不 panic 即过；投影路径整体跳过。
	if err := m.Publish(context.Background(), "s", "", nil, agentloop.EventRoundStart, "info",
		map[string]any{"run_id": "r", "round": 1}); err != nil {
		t.Fatalf("Publish err=%v want nil", err)
	}
}
