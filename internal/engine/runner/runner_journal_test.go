package runner

// 工具调用账本接线（批691）：内核运行时新特性在 bianque 侧的落点判据。
//
// 覆盖三条：
//  1. 作用域=会话#环节（同一环节的重试共用一个账本，跨环节互不可见）；
//  2. 账本真接线（loop 路径启动时按作用域读账本——List 被调用）；
//  3. 崩溃窗口续跑（账上说 applied 的调用 ⇒ 回填结果、**不重做**、终态收口）。
//
// 第 3 条是整件事的理由：没有账本时，进程死在「调用已施加、结果未回填」那段，
// 重试会让模型重新生成一次调用（新 callID ⇒ 新幂等键 ⇒ 同一业务动作再施加
// 一遍）。有账本 ⇒ 恢复时按账本回填，不再问模型要那次调用。

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/oagentkit/goagent-kernel/invocation"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

// ---- 账本测试桩（内存实现，只钉接线与恢复行为；存储契约由 repo 的
// invocationtest 契约套件负责）----

type memJournal struct {
	mu        sync.Mutex
	seq       uint64
	entries   map[string]map[string]*invocation.Entry // 作用域 → callID → 账目
	planCalls []string
	listCalls []string
	advances  []string
}

func newMemJournal() *memJournal {
	return &memJournal{entries: map[string]map[string]*invocation.Entry{}}
}

func (j *memJournal) Plan(_ context.Context, e invocation.Entry) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.entries[e.SessionID] == nil {
		j.entries[e.SessionID] = map[string]*invocation.Entry{}
	}
	if cur, ok := j.entries[e.SessionID][e.CallID]; ok {
		if cur.Tool != e.Tool || cur.ArgsDigest != e.ArgsDigest {
			return fmt.Errorf("%w: %s/%s", invocation.ErrIdentityConflict, e.SessionID, e.CallID)
		}
		return nil
	}
	j.seq++
	e.Seq = j.seq
	cp := e
	j.entries[e.SessionID][e.CallID] = &cp
	j.planCalls = append(j.planCalls, e.SessionID+"|"+e.CallID)
	return nil
}

func (j *memJournal) Get(_ context.Context, sessionID, callID string) (invocation.Entry, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	cur, ok := j.entries[sessionID][callID]
	if !ok {
		return invocation.Entry{}, fmt.Errorf("%w: %s/%s", invocation.ErrNotFound, sessionID, callID)
	}
	return *cur, nil
}

func (j *memJournal) List(_ context.Context, sessionID string) ([]invocation.Entry, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.listCalls = append(j.listCalls, sessionID)
	out := make([]invocation.Entry, 0, len(j.entries[sessionID]))
	for _, e := range j.entries[sessionID] {
		out = append(out, *e)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Seq < out[b].Seq })
	return out, nil
}

func (j *memJournal) Advance(_ context.Context, sessionID, callID string, to invocation.State, u invocation.Update) (invocation.Entry, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	cur, ok := j.entries[sessionID][callID]
	if !ok {
		return invocation.Entry{}, fmt.Errorf("%w: %s/%s", invocation.ErrNotFound, sessionID, callID)
	}
	if cur.State != to {
		if !invocation.CanTransition(cur.State, to) {
			return invocation.Entry{}, fmt.Errorf("%w: %s→%s", invocation.ErrIllegalTransition, cur.State, to)
		}
		cur.State = to
		if u.Result != nil {
			cur.Result = u.Result
		}
		if u.Reason != "" {
			cur.Reason = u.Reason
		}
	}
	j.advances = append(j.advances, callID+"→"+string(to))
	return *cur, nil
}

// seed 预置一条账目（模拟「上个进程死在回填之前」的现场）。
func (j *memJournal) seed(e invocation.Entry) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.entries[e.SessionID] == nil {
		j.entries[e.SessionID] = map[string]*invocation.Entry{}
	}
	j.seq++
	e.Seq = j.seq
	cp := e
	j.entries[e.SessionID][e.CallID] = &cp
}

// ---- 模型桩：记录每次请求的消息（断言回填是否进了模型上下文）----

type recordingModel struct {
	*loopMock
	mu     sync.Mutex
	inputs [][]*schema.Message
}

func (m *recordingModel) record(in []*schema.Message) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make([]*schema.Message, len(in))
	copy(cp, in)
	m.inputs = append(m.inputs, cp)
}

func (m *recordingModel) Generate(ctx context.Context, in []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	m.record(in)
	return m.loopMock.Generate(ctx, in, opts...)
}

func (m *recordingModel) Stream(ctx context.Context, in []*schema.Message, opts ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	m.record(in)
	return m.loopMock.Stream(ctx, in, opts...)
}

// WithTools 绑定时返回**自身**（loopMock 返回的是内层桩，会把记录面丢掉）。
func (m *recordingModel) WithTools([]*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	return m, nil
}

func (m *recordingModel) firstInput() []*schema.Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.inputs) == 0 {
		return nil
	}
	return m.inputs[0]
}

// TestInvocationScope 作用域口径：环节级（StepID=0 退化为会话级）。
func TestInvocationScope(t *testing.T) {
	cases := []struct {
		name string
		step uint64
		want string
	}{
		{"无环节归属退化为会话级", 0, "sess-1"},
		{"环节级作用域", 7, "sess-1#step:7"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := RunRequest{SessionID: "sess-1", StepID: c.step}
			if got := invocationScope(req); got != c.want {
				t.Fatalf("invocationScope=%q，want %q", got, c.want)
			}
		})
	}
}

// TestRunAgentLoopJournalWiring 账本接线：loop 路径按**环节级作用域**读账本。
func TestRunAgentLoopJournalWiring(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatalf("注册表加载失败: %v", err)
	}
	j := newMemJournal()
	r := NewRunner(out.Reg, nil, llm.NewStaticRouter(&loopMock{inner: llm.NewMockChatModel()})).
		WithInvocationJournal(j)

	req := baseReq("platform/ask-ops")
	req.StepID = 42
	if _, err := r.Run(t.Context(), req); err != nil {
		t.Fatalf("运行失败: %v", err)
	}
	if len(j.listCalls) == 0 {
		t.Fatal("账本未接线：loop 路径启动时 List 从未被调用")
	}
	want := "sess-0907-x1y2z3#step:42"
	for _, got := range j.listCalls {
		if got != want {
			t.Fatalf("账本作用域应为 %q，got %q（跨环节串读会把旧环节的调用注入新上下文）", want, got)
		}
	}
	if len(j.planCalls) != 0 {
		t.Fatalf("mock 模型不产生工具调用，不应落账：%v", j.planCalls)
	}
}

// TestRunAgentLoopJournalResumesApplied 崩溃窗口续跑：账上说 applied 的调用
// ⇒ 回填结果进模型上下文、**不重做**、账目收口到 result_recorded。
func TestRunAgentLoopJournalResumesApplied(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatalf("注册表加载失败: %v", err)
	}
	const (
		scope  = "sess-0907-x1y2z3#step:9"
		callID = "call-crash-1"
		result = "seed-result: uptime 3 days"
	)
	j := newMemJournal()
	j.seed(invocation.Entry{
		SessionID:  scope,
		CallID:     callID,
		Tool:       "shell_exec",
		ArgsDigest: invocation.Digest([]byte(`{"cmd":"uptime"}`)),
		Args:       []byte(`{"cmd":"uptime"}`),
		State:      invocation.StateApplied, // 副作用已施加、结果在账上，只差回填
		Result:     []byte(result),
	})

	mock := &recordingModel{loopMock: &loopMock{inner: llm.NewMockChatModel()}}
	r := NewRunner(out.Reg, nil, llm.NewStaticRouter(mock)).WithInvocationJournal(j)

	req := baseReq("platform/ask-ops")
	req.StepID = 9
	if _, err := r.Run(t.Context(), req); err != nil {
		t.Fatalf("运行失败: %v", err)
	}

	// ① 账上结果必须已回填进模型上下文（模型据此继续，而不是重做）。
	if !hasToolMessage(mock.firstInput(), callID, result) {
		t.Fatalf("模型首次请求缺账上结果（callID=%s）：应回填而非重做。inputs=%v", callID, dumpRoles(mock.firstInput()))
	}
	// ② 账目收口（applied → result_recorded 终态，恢复面不再处理它）。
	got, err := j.Get(context.Background(), scope, callID)
	if err != nil {
		t.Fatalf("读账目失败: %v", err)
	}
	if got.State != invocation.StateResultRecorded {
		t.Fatalf("账目应收口到 result_recorded，got %s（未收口 ⇒ 每次启动都会重复回填）", got.State)
	}
	// ③ 不该有「重做」痕迹：applied 的调用不允许再出现 executing（那是执行面）。
	for _, a := range j.advances {
		if a == callID+"→"+string(invocation.StateExecuting) {
			t.Fatalf("applied 的调用被重做（推进到 executing）：%v", j.advances)
		}
	}
}

// hasToolMessage 判定消息序列里是否有指定 callID 的工具结果消息。
func hasToolMessage(msgs []*schema.Message, callID, want string) bool {
	for _, m := range msgs {
		if m.Role == schema.Tool && m.ToolCallID == callID && strings.Contains(m.Content, want) {
			return true
		}
	}
	return false
}

func dumpRoles(msgs []*schema.Message) []string {
	out := make([]string, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, string(m.Role)+":"+m.ToolCallID)
	}
	return out
}
