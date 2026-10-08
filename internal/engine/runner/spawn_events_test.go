// spawn 生命周期事件面单测（批次二百四十一 R4 笼子四）：dispatch_agent/dispatch_explore
// 起止成对、spawn_id 一致、step_id 取父环节 ctx、拒绝路径不发事件、sink 未注入静默。
// 注册表用真实 seed（generalist 持有 spawn 面；memory-analysis 声明 spawnable_by；
// explore 为勘探成员），模型走 mock（与 runner_test 同夹具）。
package runner

import (
	"context"
	"sync"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
)

type capturedSpawn struct {
	sessionID string
	stepID    *uint64
	typ       string
	level     string
	payload   map[string]any
}

type spawnCapture struct {
	mu   sync.Mutex
	rows []capturedSpawn
}

func (c *spawnCapture) sink(sessionID string, stepID *uint64, typ, level string, payload map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rows = append(c.rows, capturedSpawn{sessionID, stepID, typ, level, payload})
}

func (c *spawnCapture) byType(typ string) []capturedSpawn {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []capturedSpawn
	for _, r := range c.rows {
		if r.typ == typ {
			out = append(out, r)
		}
	}
	return out
}

func spawnCtx(parentStep uint64) context.Context {
	ctx := mcpclient.WithRequestMeta(context.Background(), map[string]any{
		mcpclient.MetaSessionID: "sess-1009-spawn",
		mcpclient.MetaCaller:    "platform/generalist",
	})
	return context.WithValue(ctx, ctxParentStepKey{}, parentStep)
}

func TestDispatchAgentSpawnEvents(t *testing.T) {
	rec := &spawnCapture{}
	r := testRunner(t, llm.NewMockChatModel()).WithSpawnSink(rec.sink)
	out, err := r.DispatchAgent(spawnCtx(42), "sess-1009-spawn", "platform/generalist", "localhost", "",
		"specialists/memory-analysis", "查该主机内存水位并给出结论")
	if err != nil {
		t.Fatalf("派工失败: %v", err)
	}
	if out == "" {
		t.Fatal("派工摘要为空")
	}
	started, finished := rec.byType(eventbus.EventSpawnStarted), rec.byType(eventbus.EventSpawnFinished)
	if len(started) != 1 || len(finished) != 1 {
		t.Fatalf("事件不成对: started=%d finished=%d rows=%d", len(started), len(finished), len(rec.rows))
	}
	s, f := started[0], finished[0]
	if s.sessionID != "sess-1009-spawn" || s.stepID == nil || *s.stepID != 42 {
		t.Fatalf("归属不符: session=%s step=%v", s.sessionID, s.stepID)
	}
	if s.payload["spawn_id"] == nil || s.payload["spawn_id"] != f.payload["spawn_id"] {
		t.Fatalf("spawn_id 未配对: %v / %v", s.payload["spawn_id"], f.payload["spawn_id"])
	}
	if s.payload["caller"] != "platform/generalist" || s.payload["target"] != "specialists/memory-analysis" || s.payload["mode"] != "single" {
		t.Fatalf("started payload 键形不符: %v", s.payload)
	}
	if s.payload["detail"] == nil || s.payload["host"] != "localhost" {
		t.Fatalf("started 缺 detail/host: %v", s.payload)
	}
	if f.payload["status"] != "ok" || f.level != "info" {
		t.Fatalf("finished 终态不符: %v level=%s", f.payload, f.level)
	}
	if f.payload["latency_ms"] == nil {
		t.Fatalf("finished 缺 latency_ms: %v", f.payload)
	}
}

// TestDispatchAgentGuardDenyNoEvents 笼子 1/2 拒绝路径（未在册/自派）不发事件——
// 事件只描述真实发生的派工，拒绝文本走 tool_result 回包面。
func TestDispatchAgentGuardDenyNoEvents(t *testing.T) {
	rec := &spawnCapture{}
	r := testRunner(t, llm.NewMockChatModel()).WithSpawnSink(rec.sink)
	if _, err := r.DispatchAgent(spawnCtx(1), "sess-1009-spawn", "platform/generalist", "", "", "specialists/no-such", "x"); err == nil {
		t.Fatal("未在册目标应拒")
	}
	if _, err := r.DispatchAgent(spawnCtx(1), "sess-1009-spawn", "platform/generalist", "", "", "platform/generalist", "x"); err == nil {
		t.Fatal("自派应拒")
	}
	if len(rec.rows) != 0 {
		t.Fatalf("拒绝路径不应发事件: %v", rec.rows)
	}
}

// TestDispatchExploreSpawnEvents 勘探扇出每路各一对（去重后 2 路）、spawn_id 互异、
// mode=explore、target 钉 platform/explore。
func TestDispatchExploreSpawnEvents(t *testing.T) {
	rec := &spawnCapture{}
	r := testRunner(t, llm.NewMockChatModel()).WithSpawnSink(rec.sink)
	if _, err := r.DispatchExplore(spawnCtx(7), "sess-1009-spawn", "localhost", "",
		[]string{"站内可行性", "外部替代方案", "站内可行性"}); err != nil {
		t.Fatalf("勘探失败: %v", err)
	}
	started, finished := rec.byType(eventbus.EventSpawnStarted), rec.byType(eventbus.EventSpawnFinished)
	if len(started) != 2 || len(finished) != 2 {
		t.Fatalf("每路应各一对: started=%d finished=%d", len(started), len(finished))
	}
	if started[0].payload["spawn_id"] == started[1].payload["spawn_id"] {
		t.Fatal("两路 spawn_id 不应相同")
	}
	for _, ev := range started {
		if ev.payload["mode"] != "explore" || ev.payload["target"] != "platform/explore" {
			t.Fatalf("explore 事件键形不符: %v", ev.payload)
		}
		if ev.stepID == nil || *ev.stepID != 7 {
			t.Fatalf("父环节归属不符: %v", ev.stepID)
		}
	}
	for _, ev := range finished {
		if ev.payload["status"] != "ok" {
			t.Fatalf("勘探终态应 ok: %v", ev.payload)
		}
	}
}

// TestSpawnSinkNilQuiet 未注入 sink（测试直构 Runner/存量装配）→ 派工照常、静默无事件。
func TestSpawnSinkNilQuiet(t *testing.T) {
	r := testRunner(t, llm.NewMockChatModel())
	if _, err := r.DispatchAgent(spawnCtx(3), "sess-1009-spawn", "platform/generalist", "", "",
		"specialists/memory-analysis", "查内存"); err != nil {
		t.Fatalf("nil sink 不应影响派工: %v", err)
	}
}
