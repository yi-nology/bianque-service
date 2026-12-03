// Reconcile 对账裁决缝接线（批703，runtime v0.7.0 agentloop.Reconcile 红利落地）：
// 恢复路径遇 uncertain 账目时宿主裁决放行重做 vs 缺省 uncertain 收口。
//
// 场景构造：Journal 预置一条 uncertain 账目（模拟「崩在执行、结果未知」的残留），
// 新引擎会话（同 SessionID + 同 Journal）恢复时按账本续跑。
// 两条判据：
//  1. Reconcile=nil（上游缺省）⇒ 不盲重做：工具体零执行、账目 uncertain 收口、
//     运行成功收尾（「标记不确定」是恢复的安全出口，不是失败）；
//  2. Reconcile 放行（runner 只装纯只读步骤）⇒ 重做恰好一次、结果回喂、账目收口。
//
// 模型桩恒回终答（恢复由账本驱动，模型只负责收口——不发起新工具调用，
// 避免 fakeToolModel 的次数脚本在恢复历史里再铸一次同 ID 调用）。
package runtimeface

import (
	"context"
	"errors"
	"github.com/oagentkit/agent/roundguard"
	"sync"
	"testing"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/yi-nology/goagent-kernel/invocation"
	"github.com/yi-nology/goagent-runtime/pipeline"
)

// journalStub invocation.Store 记录桩：内存 map + 自增 Seq；Advance 不做转移
// 词表校验（契约正确性归 invocationtest 套件与本仓 repo 侧 sidetest，这里只钉接线）。
type journalStub struct {
	mu      sync.Mutex
	entries map[string]invocation.Entry // key: sessionID + "|" + callID
	seq     uint64
}

func (s *journalStub) Plan(_ context.Context, e invocation.Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := e.SessionID + "|" + e.CallID
	if _, ok := s.entries[k]; ok {
		return nil // 幂等：同身份重放无操作
	}
	s.seq++
	e.Seq = s.seq
	if e.State == "" {
		e.State = invocation.StatePlanned
	}
	s.entries[k] = e
	return nil
}

func (s *journalStub) Get(_ context.Context, sessionID, callID string) (invocation.Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[sessionID+"|"+callID]
	if !ok {
		return invocation.Entry{}, invocation.ErrNotFound
	}
	return e, nil
}

func (s *journalStub) List(_ context.Context, sessionID string) ([]invocation.Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]invocation.Entry, 0)
	for k, e := range s.entries {
		if len(k) > len(sessionID) && k[:len(sessionID)] == sessionID && k[len(sessionID)] == '|' {
			out = append(out, e)
		}
	}
	// 按 Seq 升序（桩数据量小，插入序即序）
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].Seq < out[j-1].Seq; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out, nil
}

func (s *journalStub) Advance(_ context.Context, sessionID, callID string, to invocation.State, u invocation.Update) (invocation.Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := sessionID + "|" + callID
	e, ok := s.entries[k]
	if !ok {
		return invocation.Entry{}, invocation.ErrNotFound
	}
	e.State = to
	if u.Result != nil {
		e.Result = u.Result
	}
	s.entries[k] = e
	return e, nil
}

// seedUncertain 预置一条 uncertain 账目（崩在执行、结果未知的残留形态）。
func (s *journalStub) seedUncertain(sessionID, callID, tool string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	s.entries[sessionID+"|"+callID] = invocation.Entry{
		SessionID: sessionID, CallID: callID, Tool: tool,
		Args: []byte(`{}`), State: invocation.StateUncertain,
		Reason: "测试预置：执行中崩溃", Seq: s.seq,
	}
}

// finalOnlyModel 恒回终答的模型桩（不发起新工具调用；恢复由账本驱动）。
type finalOnlyModel struct{ calls int }

func (f *finalOnlyModel) Generate(_ context.Context, _ []*schema.Message, _ ...einomodel.Option) (*schema.Message, error) {
	f.calls++
	return &schema.Message{Role: schema.Assistant, Content: "终答"}, nil
}

func (f *finalOnlyModel) Stream(_ context.Context, _ []*schema.Message, _ ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, errors.New("finalOnlyModel: 不支持流式")
}

func (f *finalOnlyModel) WithTools(tools []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	return f, nil
}

// TestEngineUncertainWithoutReconcileDoesNotRedo 缺省出口：不猜不重做。
func TestEngineUncertainWithoutReconcileDoesNotRedo(t *testing.T) {
	j := &journalStub{entries: map[string]invocation.Entry{}}
	j.seedUncertain("sess-rec", "tc-1", "echo")
	var ran int
	eng, err := NewEngine(t.Context(), EngineConfig{Journal: j})
	if err != nil {
		t.Fatalf("引擎装配失败: %v", err)
	}
	defer func() { _ = eng.Close() }()
	sess, err := eng.Session(t.Context(), SessionSpec{
		ID: "sess-rec", ModelKey: "k1", System: "sys",
		Tools:  []pipeline.Tool{echoTool(&ran)},
		Budget: roundguard.Budget{MaxRounds: 4},
		Model:  &finalOnlyModel{},
	})
	if err != nil {
		t.Fatalf("打开会话失败: %v", err)
	}
	res, err := sess.Run(t.Context(), "hi")
	if err != nil {
		t.Fatalf("运行应成功收口（uncertain 标记是安全出口非失败）: %v", err)
	}
	if ran != 0 {
		t.Fatalf("无 Reconcile 时不得盲重做：工具体执行了 %d 次", ran)
	}
	if res.ToolCalls != 0 {
		t.Fatalf("重做的调用不应计入 ToolCalls: %d", res.ToolCalls)
	}
	// 账目保持 uncertain（上游 closeCall 不终态化——「必须先对账」留账待宿主，
	// 终态化只发生在重做/回填路径；本仓批695 裁决面可后续收口该残留）。
	e, gerr := j.Get(t.Context(), "sess-rec", "tc-1")
	if gerr != nil {
		t.Fatalf("账目应存在: %v", gerr)
	}
	if e.State != invocation.StateUncertain {
		t.Fatalf("无 Reconcile 时账目应保持 uncertain（不猜），got %s", e.State)
	}
}

// TestEngineUncertainReconcileRedo 放行出口：恢复重做恰好一次。
func TestEngineUncertainReconcileRedo(t *testing.T) {
	j := &journalStub{entries: map[string]invocation.Entry{}}
	j.seedUncertain("sess-rec", "tc-1", "echo")
	var ran, decided int
	eng, err := NewEngine(t.Context(), EngineConfig{Journal: j})
	if err != nil {
		t.Fatalf("引擎装配失败: %v", err)
	}
	defer func() { _ = eng.Close() }()
	sess, err := eng.Session(t.Context(), SessionSpec{
		ID: "sess-rec", ModelKey: "k1", System: "sys",
		Tools:  []pipeline.Tool{echoTool(&ran)},
		Budget: roundguard.Budget{MaxRounds: 4},
		Model:  &finalOnlyModel{},
		Reconcile: func(context.Context, string, invocation.Entry) (invocation.State, []byte, error) {
			decided++
			// 只读工具：未知结果按未生效放行重做（与 runner 装配闭包同一结论）。
			return invocation.StateExecuting, nil, nil
		},
	})
	if err != nil {
		t.Fatalf("打开会话失败: %v", err)
	}
	res, err := sess.Run(t.Context(), "hi")
	if err != nil {
		t.Fatalf("恢复重做应成功: %v", err)
	}
	if decided != 1 {
		t.Fatalf("裁决应恰好一次: %d", decided)
	}
	if ran != 1 {
		t.Fatalf("工具体应恢复重做一次，实际 %d 次", ran)
	}
	if res.ToolCalls != 1 {
		t.Fatalf("重做的调用应计入 ToolCalls: %d", res.ToolCalls)
	}
	e, gerr := j.Get(t.Context(), "sess-rec", "tc-1")
	if gerr != nil {
		t.Fatalf("账目应存在: %v", gerr)
	}
	if e.State != invocation.StateResultRecorded {
		t.Fatalf("重做后账目应收口 result_recorded，got %s", e.State)
	}
	if len(e.Result) == 0 {
		t.Fatal("重做结果应落账")
	}
}
