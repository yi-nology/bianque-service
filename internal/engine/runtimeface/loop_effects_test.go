// 持久副作用闸接线（批694）：Engine 把 Effects 交给工具管线（而不是内存
// effect store）。
//
// 两条判据：
//  1. 授予 → 执行 → 记账：工具真跑一次，闸的 Acquire/Complete 各一次，
//     action 的 Key/Resource 形态正确（callID / 会话#环节+工具）；
//  2. 重放 → **不执行**：闸说「做过」时工具体一次都不跑（这是「至多施加一次」
//     的实际意义；用内存闸时这条永远看不到）。
//
// 记录型 Store 是**测试桩**：契约正确性归 repo 的 sidetest 套件，这里只钉接线。
package runtimeface

import (
	"context"
	"errors"
	"github.com/oagentkit/agent/roundguard"
	"sync"
	"testing"
	"time"

	einomodel "github.com/cloudwego/eino/components/model"

	"github.com/yi-nology/goagent-kernel/sideeffect"

	"github.com/yi-nology/goagent-runtime/pipeline"
)

// gateProbeStore sideeffect.Store 的记录桩：只实现引擎路径会用到的语义。
type gateProbeStore struct {
	mu sync.Mutex

	// replay 非空 ⇒ Acquire 返回重放（此前已施加过）。
	replay []byte

	acquires  int
	completes int
	lastAct   sideeffect.Action
	lease     sideeffect.Lease
}

func (s *gateProbeStore) Acquire(_ context.Context, act sideeffect.Action, ttl time.Duration) (sideeffect.Outcome, sideeffect.Lease, sideeffect.Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.acquires++
	s.lastAct = act
	if s.replay != nil {
		return sideeffect.OutcomeReplayed, sideeffect.Lease{}, sideeffect.Result{Payload: s.replay}, nil
	}
	s.lease = sideeffect.Lease{Resource: act.Resource, Fence: 1, Holder: "probe-holder", TTL: ttl}
	return sideeffect.OutcomeApplied, s.lease, sideeffect.Result{}, nil
}

func (s *gateProbeStore) Complete(_ context.Context, _ sideeffect.Action, _ sideeffect.Lease, res sideeffect.Result) (sideeffect.Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.completes++
	return res, nil
}

func (s *gateProbeStore) Renew(_ context.Context, _ sideeffect.Action, lease sideeffect.Lease, ttl time.Duration) (sideeffect.Lease, error) {
	lease.TTL = ttl
	return lease, nil
}

func (s *gateProbeStore) Release(context.Context, sideeffect.Action, sideeffect.Lease) error {
	return nil
}

func (s *gateProbeStore) Abandon(context.Context, sideeffect.Action, sideeffect.Lease, string) error {
	return nil
}

func (s *gateProbeStore) MarkUncertain(context.Context, sideeffect.Action, sideeffect.Lease, string) error {
	return nil
}

func (s *gateProbeStore) ResolveUncertain(context.Context, sideeffect.Action, sideeffect.Resolution) (sideeffect.Outcome, sideeffect.Result, error) {
	return sideeffect.OutcomeContended, sideeffect.Result{}, errors.New("gateProbeStore: 未使用")
}

func (s *gateProbeStore) ResolveUncertainOwned(context.Context, sideeffect.Action, sideeffect.Resolution, string) (sideeffect.Outcome, sideeffect.Result, error) {
	return sideeffect.OutcomeContended, sideeffect.Result{}, errors.New("gateProbeStore: 未使用")
}

func (s *gateProbeStore) BeginReconcile(context.Context, sideeffect.Action, time.Duration) (sideeffect.Reconcile, error) {
	return sideeffect.Reconcile{}, errors.New("gateProbeStore: 未使用")
}

// echoTool 记一次执行的工具面（fakeToolModel 第一轮调用它）。
func echoTool(ran *int) pipeline.Tool {
	return pipeline.Tool{
		Name:        "echo",
		Description: "回显",
		Parameters:  []byte(`{"type":"object"}`),
		Safe:        true,
		Handler: func(_ context.Context, args []byte) (string, error) {
			*ran++
			return "echo:" + string(args), nil
		},
	}
}

// TestEngineUsesPersistentEffectGate 授予路径：闸真被使用且记账一次。
func TestEngineUsesPersistentEffectGate(t *testing.T) {
	probe := &gateProbeStore{}
	var ran int
	eng, err := NewEngine(t.Context(), EngineConfig{Effects: probe})
	if err != nil {
		t.Fatalf("引擎装配失败: %v", err)
	}
	defer func() { _ = eng.Close() }()
	sess, err := eng.Session(t.Context(), SessionSpec{
		ID: "sess-probe", ModelKey: "k1", System: "sys",
		Tools:  []pipeline.Tool{echoTool(&ran)},
		Budget: roundguard.Budget{MaxRounds: 4},
		Model:  &fakeToolModel{},
	})
	if err != nil {
		t.Fatalf("打开会话失败: %v", err)
	}
	res, err := sess.Run(t.Context(), "hi")
	if err != nil {
		t.Fatalf("运行失败: %v", err)
	}
	if ran != 1 || res.ToolCalls != 1 {
		t.Fatalf("工具应执行一次：ran=%d toolCalls=%d", ran, res.ToolCalls)
	}
	probe.mu.Lock()
	defer probe.mu.Unlock()
	if probe.acquires != 1 || probe.completes != 1 {
		t.Fatalf("闸调用次数不符：acquire=%d complete=%d（应为 1/1）", probe.acquires, probe.completes)
	}
	if string(probe.lastAct.Key) != "tc-1" {
		t.Fatalf("幂等键应为调用 ID（tc-1），got %q", string(probe.lastAct.Key))
	}
	if probe.lastAct.Resource != "sess-probe/echo" {
		t.Fatalf("资源键应为「会话/工具」（sess-probe/echo），got %q", probe.lastAct.Resource)
	}
}

// TestEngineEffectGateReplaySkipsHandler 重放路径：闸说「做过」⇒ 工具不执行，
// 既有结果回喂模型。
func TestEngineEffectGateReplaySkipsHandler(t *testing.T) {
	probe := &gateProbeStore{replay: []byte("saved-result")}
	var ran int
	eng, err := NewEngine(t.Context(), EngineConfig{Effects: probe})
	if err != nil {
		t.Fatalf("引擎装配失败: %v", err)
	}
	defer func() { _ = eng.Close() }()
	sess, err := eng.Session(t.Context(), SessionSpec{
		ID: "sess-probe", ModelKey: "k1", System: "sys",
		Tools:  []pipeline.Tool{echoTool(&ran)},
		Budget: roundguard.Budget{MaxRounds: 4},
		Model:  &fakeToolModel{},
	})
	if err != nil {
		t.Fatalf("打开会话失败: %v", err)
	}
	if _, err := sess.Run(t.Context(), "hi"); err != nil {
		t.Fatalf("运行失败: %v", err)
	}
	if ran != 0 {
		t.Fatalf("重放时工具体不得执行，实际执行了 %d 次", ran)
	}
	probe.mu.Lock()
	defer probe.mu.Unlock()
	if probe.acquires != 1 || probe.completes != 0 {
		t.Fatalf("重放不应走 Complete：acquire=%d complete=%d", probe.acquires, probe.completes)
	}
}

// 编译期：桩满足契约（若 Store 增方法，这里先红）。
var _ sideeffect.Store = (*gateProbeStore)(nil)
var _ einomodel.ToolCallingChatModel = (*fakeToolModel)(nil)
