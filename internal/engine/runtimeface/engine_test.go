package runtimeface

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/oagentkit/agent/roundguard"

	"github.com/yi-nology/goagent-kernel/checkpoint"
	"github.com/yi-nology/goagent-kernel/contract"
	"github.com/yi-nology/goagent-kernel/eventbus"

	"github.com/yi-nology/goagent-runtime/agentloop"
	"github.com/yi-nology/goagent-runtime/pipeline"
	"github.com/yi-nology/goagent-runtime/storage"
)

// Engine 判据用例（批713）。判据不另写：会话语义/恢复/账本归 runtime 与
// agentloop 既有用例；这里钉宿主装配面的三件事——
//
//	① 会话跑通 + 快照状态投影（Status）
//	② 事件经 runtime 级 Observer 分派到 Bind 的出口（流式/工具事件可达宿主）
//	③ 快照持久跨引擎实例（同存储重开：Status 存活 + 同 ID 续跑成功）
//
// ④ 装配闸：空 ID / 零预算 / 空 ModelKey / 持久快照缺持久副作用闸 拒绝
//（fail-closed）。

func engineEchoTool() pipeline.Tool {
	return pipeline.Tool{
		Name:        "echo",
		Description: "回显入参",
		Parameters:  []byte(`{"type":"object","properties":{"text":{"type":"string"}}}`),
		Safe:        true,
		Handler: func(_ context.Context, _ []byte) (string, error) {
			return "echo-ok", nil
		},
	}
}

func engineCollectSink(mu *sync.Mutex, out *[]eventbus.Event) func(eventbus.Event) {
	return func(ev eventbus.Event) {
		mu.Lock()
		*out = append(*out, ev)
		mu.Unlock()
	}
}

// engineAwaitEvents 有界等待异步投递：bus → observe.Attach → Sink 是异步链
// （订阅 channel + 转发 goroutine），Run 返回 ≠ 目标事件已送达——断言前按
// 期限轮询**目标谓词**（实弹：按「任意 1 条」轮询时先到的 round 类事件会
// 让轮询空转返回，高负载下 tool_call 迟到即误红）。等不到时由调用方原有
// 断言判负，判据语义不变。
func engineAwaitEvents(mu *sync.Mutex, got *[]eventbus.Event, match func(eventbus.Event) bool) {
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		hit := false
		for _, ev := range *got {
			if match(ev) {
				hit = true
				break
			}
		}
		mu.Unlock()
		if hit || time.Now().After(deadline) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// memCASStore 测试专用内存 StoreCAS（kernel checkpoint.StoreCAS 契约的双）：
// SaveIfNewer 按契约做条件更新——已持久化序号**严格小于**新序号才写；Seq==0
// 一律 ErrStaleSeq 且不写（kernel v0.33.0 契约）；Load 无记录 ErrNotFound。
// 落库前 Clone（kernel Snapshot.Clone 契约：实现必须拷贝，不得持引用）。
type memCASStore struct {
	mu    sync.Mutex
	snaps map[string]checkpoint.Snapshot
}

func newMemCASStore() *memCASStore {
	return &memCASStore{snaps: map[string]checkpoint.Snapshot{}}
}

func (s *memCASStore) SaveIfNewer(_ context.Context, snap checkpoint.Snapshot) error {
	if snap.Seq == 0 {
		return checkpoint.ErrStaleSeq
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.snaps[snap.RunID]; ok && cur.Seq >= snap.Seq {
		return checkpoint.ErrStaleSeq
	}
	s.snaps[snap.RunID] = snap.Clone()
	return nil
}

func (s *memCASStore) Load(_ context.Context, runID string) (checkpoint.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, ok := s.snaps[runID]
	if !ok {
		return checkpoint.Snapshot{}, checkpoint.ErrNotFound
	}
	return snap.Clone(), nil
}

var _ checkpoint.StoreCAS = (*memCASStore)(nil)

// memEventStore 测试专用内存 eventbus.Store（kernel 契约最小面）：Insert 追加
// 切片并返回**存储铸造**的自增游标（权威游标由实现回填，单调唯一）。
type memEventStore struct {
	mu     sync.Mutex
	next   uint64
	events []eventbus.Event
}

func (s *memEventStore) Insert(_ context.Context, ev eventbus.Event) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	ev.ID = s.next
	s.events = append(s.events, ev)
	return s.next, nil
}

var _ eventbus.Store = (*memEventStore)(nil)

func TestEngineSessionRunSucceeds(t *testing.T) {
	ctx := context.Background()
	eng, err := NewEngine(ctx, EngineConfig{})
	if err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	defer func() { _ = eng.Close() }()

	fm := &fakeToolModel{}
	sess, err := eng.Session(ctx, SessionSpec{
		ID: "s-eng-1", ModelKey: "k1", Budget: roundguard.Budget{MaxRounds: 4},
		Model: fm, Tools: []pipeline.Tool{engineEchoTool()},
	})
	if err != nil {
		t.Fatalf("Session 失败: %v", err)
	}
	res, err := sess.Run(ctx, "请调用 echo")
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	if res.Status != contract.StatusSucceeded || res.Final != "终答" {
		t.Fatalf("应 succeeded/终答, got status=%s final=%q", res.Status, res.Final)
	}
	st, err := eng.Status(ctx, "s-eng-1")
	if err != nil {
		t.Fatalf("Status 失败: %v", err)
	}
	if !st.Exists || st.Status != contract.StatusSucceeded || st.Seq == 0 {
		t.Fatalf("快照应存活且 succeeded, got %+v", st)
	}
}

func TestEngineEventsViaBind(t *testing.T) {
	ctx := context.Background()
	eng, err := NewEngine(ctx, EngineConfig{})
	if err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	defer func() { _ = eng.Close() }()

	var mu sync.Mutex
	var got []eventbus.Event
	eng.Bind("s-eng-2", engineCollectSink(&mu, &got))
	defer eng.Unbind("s-eng-2")

	sess, err := eng.Session(ctx, SessionSpec{
		ID: "s-eng-2", ModelKey: "k1", Budget: roundguard.Budget{MaxRounds: 4},
		Model: &fakeToolModel{}, Tools: []pipeline.Tool{engineEchoTool()},
	})
	if err != nil {
		t.Fatalf("Session 复位失败: %v", err)
	}
	if _, err := sess.Run(ctx, "请调用 echo"); err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	engineAwaitEvents(&mu, &got, func(ev eventbus.Event) bool { return ev.Type == agentloop.EventToolCall })
	mu.Lock()
	defer mu.Unlock()
	var sawToolCall bool
	for _, ev := range got {
		if ev.SessionID != "s-eng-2" {
			t.Fatalf("分派应按 sessionID 过滤, got %q", ev.SessionID)
		}
		if ev.Type == agentloop.EventToolCall {
			sawToolCall = true
		}
	}
	if !sawToolCall {
		t.Fatalf("应收到工具调用事件, got %d 条", len(got))
	}
}

// TestEngineEventsPersistToStore 持久事件面判据（批714）：EngineConfig 注入
// Events（kernel eventbus.Store）后，DurablePublisher 两步路径真接通——工具
// 调用事件经 emitter 逐条落店。Insert 在发布轮次内同步调用（落库成功才广播），
// 断言直接查店，不走 bus→Sink 的异步链（与 Bind 判据用例的轮询形态区别开）。
func TestEngineEventsPersistToStore(t *testing.T) {
	ctx := context.Background()
	evs := &memEventStore{}
	eng, err := NewEngine(ctx, EngineConfig{
		Snapshots: newMemCASStore(),
		Events:    evs,
		Effects:   storage.NewMem().Effects(),
	})
	if err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	defer func() { _ = eng.Close() }()

	sess, err := eng.Session(ctx, SessionSpec{
		ID: "s-eng-4", ModelKey: "k1", Budget: roundguard.Budget{MaxRounds: 4},
		Model: &fakeToolModel{}, Tools: []pipeline.Tool{engineEchoTool()},
	})
	if err != nil {
		t.Fatalf("Session 失败: %v", err)
	}
	if _, err := sess.Run(ctx, "请调用 echo"); err != nil {
		t.Fatalf("Run 失败: %v", err)
	}

	evs.mu.Lock()
	defer evs.mu.Unlock()
	sawToolCall := false
	sawForeign := false
	for _, ev := range evs.events {
		if ev.SessionID == "s-eng-4" && ev.Type == agentloop.EventToolCall {
			sawToolCall = true
		}
		if ev.ID == 0 {
			sawForeign = true // 权威游标必须由存储铸造（0 = 未回填）
		}
	}
	if !sawToolCall {
		t.Fatalf("事件店应含本会话的工具调用事件, got %d 条", len(evs.events))
	}
	if sawForeign {
		t.Fatal("Insert 应回填权威游标（自增 ID 不得为 0）")
	}
}

// TestEngineSessionConfigIsolation 会话口径隔离判据（核盘缺陷回归）：同
// ModelKey 的两个环节（不同 session ID）不得共享 Loop——bianque 的 system
// 按环节组装（todo 提醒/工具缺失声明/会话设定都拼在 system 里），环节间
// 必然不同；按 ModelKey 缓存会把首个环节的口径焊死给后续环节。修复前
// （ModelKey 缓存）环节 B 拿到 SYS-A，本用例红；修复后（sessionID 缓存）绿。
// 两个 fakeToolModel 是独立状态机（calls 计数/lastIn 各自记录），各会话
// 各用各的实例，断言互不串扰。
func TestEngineSessionConfigIsolation(t *testing.T) {
	ctx := context.Background()
	eng, err := NewEngine(ctx, EngineConfig{})
	if err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	defer func() { _ = eng.Close() }()

	f1, f2 := &fakeToolModel{}, &fakeToolModel{}
	s1, err := eng.Session(ctx, SessionSpec{
		ID: "s-iso-a", ModelKey: "k-shared", Budget: roundguard.Budget{MaxRounds: 4},
		Model: f1, Tools: []pipeline.Tool{engineEchoTool()}, System: "SYS-A",
	})
	if err != nil {
		t.Fatalf("Session A 失败: %v", err)
	}
	s2, err := eng.Session(ctx, SessionSpec{
		ID: "s-iso-b", ModelKey: "k-shared", Budget: roundguard.Budget{MaxRounds: 4},
		Model: f2, Tools: []pipeline.Tool{engineEchoTool()}, System: "SYS-B",
	})
	if err != nil {
		t.Fatalf("Session B 失败: %v", err)
	}
	if _, err := s1.Run(ctx, "请调用 echo"); err != nil {
		t.Fatalf("Run A 失败: %v", err)
	}
	if _, err := s2.Run(ctx, "请调用 echo"); err != nil {
		t.Fatalf("Run B 失败: %v", err)
	}
	if len(f1.lastIn) == 0 || f1.lastIn[0].Content != "SYS-A" {
		t.Fatalf("环节 A 应收到 SYS-A 系统提示, got %+v", f1.lastIn)
	}
	if len(f2.lastIn) == 0 || f2.lastIn[0].Content != "SYS-B" {
		t.Fatalf("环节 B 应收到 SYS-B 系统提示（修复前会拿到 A 的口径）, got %+v", f2.lastIn)
	}
}

func TestEnginePersistAcrossEngines(t *testing.T) {
	ctx := context.Background()
	// 注入形态（批714）：两个 Engine 共享同一份 StoreCAS 店与副作用闸
	//（模拟「宿主重启后重开引擎」——存储事实跨引擎存活，进程内登记表归零）。
	snaps := newMemCASStore()
	effects := storage.NewMem().Effects()
	eng, err := NewEngine(ctx, EngineConfig{Snapshots: snaps, Effects: effects})
	if err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	sess, err := eng.Session(ctx, SessionSpec{
		ID: "s-eng-3", ModelKey: "k1", Budget: roundguard.Budget{MaxRounds: 4},
		Model: &fakeToolModel{}, Tools: []pipeline.Tool{engineEchoTool()},
	})
	if err != nil {
		t.Fatalf("Session 失败: %v", err)
	}
	if _, err := sess.Run(ctx, "请调用 echo"); err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	seq1, err := eng.Status(ctx, "s-eng-3")
	if err != nil {
		t.Fatalf("Status 失败: %v", err)
	}
	if !seq1.Exists || seq1.Seq == 0 {
		t.Fatalf("首跑后快照应存活, got %+v", seq1)
	}
	if err := eng.Close(); err != nil {
		t.Fatalf("Close 失败: %v", err)
	}

	eng2, err := NewEngine(ctx, EngineConfig{Snapshots: snaps, Effects: effects})
	if err != nil {
		t.Fatalf("重开失败: %v", err)
	}
	defer func() { _ = eng2.Close() }()
	st, err := eng2.Status(ctx, "s-eng-3")
	if err != nil {
		t.Fatalf("Status 失败: %v", err)
	}
	if !st.Exists || st.Seq != seq1.Seq {
		t.Fatalf("快照应跨引擎存活且 Seq 相同, got %+v (首跑 %+v)", st, seq1)
	}
	sess2, err := eng2.Session(ctx, SessionSpec{
		ID: "s-eng-3", ModelKey: "k1", Budget: roundguard.Budget{MaxRounds: 4},
		Model: &fakeToolModel{}, Tools: []pipeline.Tool{engineEchoTool()},
	})
	if err != nil {
		t.Fatalf("续跑打开失败: %v", err)
	}
	res, err := sess2.Run(ctx, "再答一次")
	if err != nil {
		t.Fatalf("续跑失败: %v", err)
	}
	if res.Status != contract.StatusSucceeded {
		t.Fatalf("续跑应 succeeded, got %s", res.Status)
	}
	st2, err := eng2.Status(ctx, "s-eng-3")
	if err != nil {
		t.Fatalf("续跑后 Status 失败: %v", err)
	}
	if !st2.Exists || st2.Seq < seq1.Seq {
		t.Fatalf("续跑后 Seq 不得回退, got %+v (首跑 %+v)", st2, seq1)
	}
}

func TestEngineAssemblyGates(t *testing.T) {
	ctx := context.Background()
	eng, err := NewEngine(ctx, EngineConfig{})
	if err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	defer func() { _ = eng.Close() }()

	if _, err := eng.Session(ctx, SessionSpec{ModelKey: "k", Budget: roundguard.Budget{MaxRounds: 2}, Model: &fakeToolModel{}}); err == nil {
		t.Fatalf("空 ID 应被拒")
	}
	if _, err := eng.Session(ctx, SessionSpec{ID: "s", ModelKey: "k", Model: &fakeToolModel{}}); err == nil {
		t.Fatalf("零预算应被拒")
	}
	if _, err := eng.Session(ctx, SessionSpec{ID: "s", Budget: roundguard.Budget{MaxRounds: 2}, Model: &fakeToolModel{}}); err == nil {
		t.Fatalf("空 ModelKey 应被拒")
	}
	// 装配级闸（fail-closed）：持久快照配内存副作用闸=恢复对账拿不到事实。
	if _, err := NewEngine(ctx, EngineConfig{Snapshots: newMemCASStore()}); err == nil {
		t.Fatalf("Snapshots 非 nil 而 Effects nil 应被拒")
	}
}
