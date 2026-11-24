package runner

import (
	"context"
	"errors"
	"strings"
	"testing"

	agentrun "github.com/oagentkit/agent/agentrun"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

// loopMock 带 WithTools 的模型桩（静态路由收 BaseChatModel；loop 路径的
// EinoModel 需要 ToolCallingChatModel）：Generate 转发 MockChatModel 的合规
// 报告文本，WithTools 返回自身（绑定面记录不拦）。
type loopMock struct {
	inner  *llm.MockChatModel
	bounds int
}

func (m *loopMock) Generate(ctx context.Context, in []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	return m.inner.Generate(ctx, in, opts...)
}

func (m *loopMock) Stream(ctx context.Context, in []*schema.Message, opts ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	return m.inner.Stream(ctx, in, opts...)
}

func (m *loopMock) WithTools(_ []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	m.bounds++
	return m, nil
}

// loopRunner 装配 seed 注册表 + loopMock 路由的 Runner。
func loopRunner(t *testing.T, mock *loopMock) *Runner {
	t.Helper()
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatalf("注册表加载失败: %v", err)
	}
	return NewRunner(out.Reg, nil, llm.NewStaticRouter(mock))
}

// TestRunAgentLoopPath 主用例（批668 面1b；批670 起缺省路径）：缺省（不设
// 开关）即走 loop——OnAgentLoop 显形走了哪条路；走了 loop（used=true）时
// 报告仍与 agentrun 路径同口径（协议校验过的合规报告）。
func TestRunAgentLoopPath(t *testing.T) {
	mock := &loopMock{inner: llm.NewMockChatModel()}
	r := loopRunner(t, mock)
	req := baseReq("platform/ask-ops")
	var gotStatus string
	var gotUsed bool
	var called int
	req.OnAgentLoop = func(status string, rounds, toolCalls int, used bool) {
		called++
		gotStatus, gotUsed = status, used
	}
	report, err := r.Run(t.Context(), req)
	if err != nil {
		t.Fatalf("运行失败: %v", err)
	}
	if report.AgentName == "" || report.Confidence == "" {
		t.Fatalf("报告不完整: %+v", report)
	}
	if called != 1 {
		t.Fatalf("OnAgentLoop 应恰回调 1 次，got %d", called)
	}
	if gotUsed && gotStatus != "succeeded" {
		t.Fatalf("走了 loop 应 succeeded，got %s", gotStatus)
	}
	t.Logf("路径显形: used=%v status=%s（fallback=回落条件命中，回落路径本身由回落用例钉）", gotUsed, gotStatus)
}

// streamableTool 只实现 StreamableTool（Info + StreamableRun，无
// InvokableRun）——回落触发器的正确形态：真 eino 工具必须是
// invokable/streamable/enhanced 之一，纯 Info 工具两条路径上都不存在
// （首版用纯 Info 桩被 agentrun 同样拒掉，实弹订正）。
type streamableTool struct{ name string }

func (t streamableTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: t.name}, nil
}

func (t streamableTool) StreamableRun(_ context.Context, _ string, _ ...tool.Option) (*schema.StreamReader[string], error) {
	return nil, errors.New("streamableTool: 测试桩不执行")
}

// TestRunAgentLoopFallbackConversionFail 回落用例：工具面含非可直调工具 ⇒
// PipelineTools 整体失败 ⇒ 回落 agentrun（used=false + OnWarn 点名），报告
// 仍产出（工具面不缩不漂：回落路径带原工具表）。
func TestRunAgentLoopFallbackConversionFail(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatalf("注册表加载失败: %v", err)
	}
	// 自定义 def：平台授予一个 streamable 型工具（agentrun 认、转换不认；
	// prompt 走 seed 真实资产）。
	reg, err := out.Reg.WithExtraDefs([]*agents.AgentDef{{
		Slug:          "test/fallback-plain",
		Name:          "回落测试",
		Layer:         "expert",
		Kind:          agents.KindLLM,
		PromptFile:    "prompt.md",
		MaxIterations: 4,
		Tools: []agents.ToolGrant{{
			Server: agents.BuiltinServerName,
			Allow:  []string{"stream_only"},
		}},
	}})
	if err != nil {
		t.Fatalf("追加 def 失败: %v", err)
	}
	mock := &loopMock{inner: llm.NewMockChatModel()}
	r := NewRunner(reg, nil, llm.NewStaticRouter(mock))
	r.WithBuiltinRegistry(map[string]tool.BaseTool{"stream_only": streamableTool{name: "stream_only"}})

	req := baseReq("test/fallback-plain")
	var gotUsed = true // 非零初值：未回调即红
	var warns []string
	req.OnAgentLoop = func(_ string, _, _ int, used bool) { gotUsed = used }
	req.OnWarn = func(w []string) { warns = append(warns, w...) }

	report, err := r.Run(t.Context(), req)
	if err != nil {
		t.Fatalf("回落路径应正常产出报告: %v", err)
	}
	if gotUsed {
		t.Fatal("非可直调工具必须回落 agentrun（used 应 false）")
	}
	if report.AgentName == "" {
		t.Fatalf("回落报告不完整: %+v", report)
	}
	joined := strings.Join(warns, "\n")
	if !strings.Contains(joined, "回落 agentrun") {
		t.Fatalf("回落应经 OnWarn 点名，got %v", warns)
	}
}

// loopEchoTool 平台内置 echo 桩（工具事件面用例的授予工具）。
type loopEchoTool struct{}

func (loopEchoTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: "loop_echo",
		Desc: "回显入参",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"text": {Type: schema.String, Desc: "要回显的文本", Required: true},
		}),
	}, nil
}

func (loopEchoTool) InvokableRun(_ context.Context, args string, _ ...tool.Option) (string, error) {
	return "echoed:" + args, nil
}

// loopScriptMock 脚本化模型：第一轮请求 loop_echo 工具调用，第二轮转
// inner（合规报告文本）。Generate/Stream 同一脚本（流式路径=单片整段流）。
type loopScriptMock struct {
	inner *llm.MockChatModel
	calls int
}

func (m *loopScriptMock) scriptRound(ctx context.Context, in []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	m.calls++
	if m.calls == 1 {
		return &schema.Message{Role: schema.Assistant, ToolCalls: []schema.ToolCall{{
			ID:   "loopc-1",
			Type: "function",
			Function: schema.FunctionCall{
				Name:      "loop_echo",
				Arguments: `{"text":"hi"}`,
			},
		}}}, nil
	}
	return m.inner.Generate(ctx, in, opts...)
}

func (m *loopScriptMock) Generate(ctx context.Context, in []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	return m.scriptRound(ctx, in, opts...)
}

func (m *loopScriptMock) Stream(ctx context.Context, in []*schema.Message, opts ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := m.scriptRound(ctx, in, opts...)
	if err != nil {
		return nil, err
	}
	sr, sw := schema.Pipe[*schema.Message](1)
	sw.Send(msg, nil)
	sw.Close()
	return sr, nil
}

func (m *loopScriptMock) WithTools(_ []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	return m, nil
}

// TestRunAgentLoopEventsParity 事件面端到端（面2 主判据）：loop 路径的
// OnEvent 与 agentrun 路径同词表同形态——tool_call（执行前、带参数与
// call_id）→ tool_result（收口、同 call_id 配对）→ 终稿 text_delta。
func TestRunAgentLoopEventsParity(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatalf("注册表加载失败: %v", err)
	}
	reg, err := out.Reg.WithExtraDefs([]*agents.AgentDef{{
		Slug:          "test/loop-events",
		Name:          "事件面测试",
		Layer:         "expert",
		Kind:          agents.KindLLM,
		PromptFile:    "prompt.md",
		MaxIterations: 4,
		Tools: []agents.ToolGrant{{
			Server: agents.BuiltinServerName,
			Allow:  []string{"loop_echo"},
		}},
	}})
	if err != nil {
		t.Fatalf("追加 def 失败: %v", err)
	}
	mock := &loopScriptMock{inner: llm.NewMockChatModel()}
	r := NewRunner(reg, nil, llm.NewStaticRouter(mock))
	r.WithBuiltinRegistry(map[string]tool.BaseTool{"loop_echo": loopEchoTool{}})

	req := baseReq("test/loop-events")
	var events []agentrun.Event
	req.OnEvent = func(ev agentrun.Event) { events = append(events, ev) }

	report, err := r.Run(t.Context(), req)
	if err != nil {
		t.Fatalf("运行失败: %v", err)
	}
	if report.AgentName == "" {
		t.Fatalf("报告不完整: %+v", report)
	}

	var callEv, resultEv, deltaCount int
	var sawPairOrder bool
	for i, ev := range events {
		switch ev.Type {
		case agentrun.EventToolCall:
			callEv++
			if ev.Tool != "loop_echo" || ev.Args != `{"text":"hi"}` || ev.CallID == "" {
				t.Fatalf("tool_call 应带工具名+参数+call_id: %+v", ev)
			}
			// 配对：同 call_id 的 tool_result 必须在其后。
			for j := i + 1; j < len(events); j++ {
				if events[j].Type == agentrun.EventToolResult && events[j].CallID == ev.CallID {
					sawPairOrder = true
				}
			}
		case agentrun.EventToolResult:
			resultEv++
			if ev.Text == "" || ev.CallID == "" {
				t.Fatalf("tool_result 应带结果内容与 call_id: %+v", ev)
			}
		case agentrun.EventTextDelta:
			deltaCount++
		}
	}
	if callEv != 1 || resultEv != 1 {
		t.Fatalf("工具事件应各恰 1 条，call=%d result=%d (%+v)", callEv, resultEv, events)
	}
	if !sawPairOrder {
		t.Fatal("tool_result 必须配对在其 tool_call 之后")
	}
	if deltaCount == 0 {
		t.Fatal("终稿应有 text_delta 增量")
	}
}

// loopFailOnce 模型瞬态失败桩：剩余失败额度内 Stream/Generate 都失败
// （额度=2：流建立失败回落整段会再吞一次失败 ⇒ 两次都失败才让 RunLoop
// 报错，runner 侧内重试第 3 次放行）。
type loopFailOnce struct {
	inner         *llm.MockChatModel
	failsLeft     int
	generateCalls int
}

func (m *loopFailOnce) failMaybe() error {
	if m.failsLeft > 0 {
		m.failsLeft--
		return errors.New("loopFailOnce: 模型瞬态失败")
	}
	return nil
}

func (m *loopFailOnce) Generate(ctx context.Context, in []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	m.generateCalls++
	if err := m.failMaybe(); err != nil {
		return nil, err
	}
	return m.inner.Generate(ctx, in, opts...)
}

func (m *loopFailOnce) Stream(ctx context.Context, in []*schema.Message, opts ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	if err := m.failMaybe(); err != nil {
		return nil, err
	}
	return m.inner.Stream(ctx, in, opts...)
}

func (m *loopFailOnce) WithTools(_ []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	return m, nil
}

// TestRunAgentLoopInnerRetry 内重试端到端（agentrun WithRetry 同语义）：
// 首跑模型瞬态失败 → attempt_retry 留痕 → 重试成功产出报告；只读工具集
// 守卫放行（echo 型只读），失败原因带进留痕文本。批670 起为缺省路径行为。
func TestRunAgentLoopInnerRetry(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatalf("注册表加载失败: %v", err)
	}
	reg, err := out.Reg.WithExtraDefs([]*agents.AgentDef{{
		Slug:          "test/loop-retry",
		Name:          "内重试测试",
		Layer:         "expert",
		Kind:          agents.KindLLM,
		PromptFile:    "prompt.md",
		MaxIterations: 4,
	}})
	if err != nil {
		t.Fatalf("追加 def 失败: %v", err)
	}
	mock := &loopFailOnce{inner: llm.NewMockChatModel(), failsLeft: 2}
	r := NewRunner(reg, nil, llm.NewStaticRouter(mock))

	req := baseReq("test/loop-retry")
	var retries []string
	req.OnEvent = func(ev agentrun.Event) {
		if ev.Type == agentrun.EventAttemptRetry {
			retries = append(retries, ev.Text)
		}
	}

	report, err := r.Run(t.Context(), req)
	if err != nil {
		t.Fatalf("重试后应成功: %v", err)
	}
	if report.AgentName == "" {
		t.Fatalf("报告不完整: %+v", report)
	}
	if len(retries) != 1 {
		t.Fatalf("应恰好 1 次 attempt_retry 留痕，got %d", len(retries))
	}
	if !strings.Contains(retries[0], "模型瞬态失败") {
		t.Fatalf("留痕应带失败原因，got %q", retries[0])
	}
}

// TestRunAgentLoopDisabled 显式关闭逃生门（批670 缺省反转后的回落开关）：
// DisableAgentLoop=true ⇒ 回落 agentrun（used=false），报告照常产出。
func TestRunAgentLoopDisabled(t *testing.T) {
	mock := &loopMock{inner: llm.NewMockChatModel()}
	r := loopRunner(t, mock)
	req := baseReq("platform/ask-ops")
	req.DisableAgentLoop = true
	// OnAgentLoop 只在 loop 分支内回调——显式关闭时分支不进 ⇒ 无回调即
	// 正确形态（非零初值陷阱在此不适用）。
	var loopCalled bool
	req.OnAgentLoop = func(_ string, _, _ int, _ bool) { loopCalled = true }
	report, err := r.Run(t.Context(), req)
	if err != nil {
		t.Fatalf("回落路径应正常产出报告: %v", err)
	}
	if loopCalled {
		t.Fatal("显式关闭不得进入 loop 分支（应无 OnAgentLoop 回调）")
	}
	if report.AgentName == "" {
		t.Fatalf("回落报告不完整: %+v", report)
	}
}

// TestRunAgentLoopProtocolRetry 协议重试在 loop 路径放开（批670）的端到端钉：
// 散文回复（协议违规）⇒ tracker 未触发（纯文本，无工具调用）⇒ 回喂重试 1 次
// 仍散文 ⇒ 报「已重试 1 次」（与 agentrun 路径同语义）；批668 的一刀切禁令
// 依据（loop 无事件⇒tracker 恒 false）已被面2 事件映射消解。
func TestRunAgentLoopProtocolRetry(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatalf("注册表加载失败: %v", err)
	}
	mock := &loopMock{inner: llm.WithProseReply()}
	r := NewRunner(out.Reg, nil, llm.NewStaticRouter(mock))
	req := baseReq("platform/ask-ops")
	var retried int
	req.OnRetryAttempt = func(reason string) { retried++ }
	_, err = r.Run(t.Context(), req)
	if err == nil {
		t.Fatal("散文回复两跑皆败应报错")
	}
	if !strings.Contains(err.Error(), "已重试 1 次") {
		t.Fatalf("错误应含协议重试语义（loop 路径应与 agentrun 同守卫）: %v", err)
	}
	if retried != 1 {
		t.Fatalf("OnRetryAttempt 应恰回调 1 次，got %d", retried)
	}
}

// TestRunAgentLoopProtocolRetryBlocked 协议重试守卫在 loop 路径同样生效：
// 首跑已执行变更类工具（tracker 经事件映射触发）⇒ 拒绝整体重跑。变更类工具
// 桩 = 名字带 run 动词的 builtin（IsMutatingTool 启发式命中）。
func TestRunAgentLoopProtocolRetryBlocked(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatalf("注册表加载失败: %v", err)
	}
	reg, err := out.Reg.WithExtraDefs([]*agents.AgentDef{{
		Slug:          "test/loop-mutating",
		Name:          "变更守卫测试",
		Layer:         "expert",
		Kind:          agents.KindLLM,
		PromptFile:    "prompt.md",
		MaxIterations: 4,
		Tools: []agents.ToolGrant{{
			Server: agents.BuiltinServerName,
			Allow:  []string{"run_chaos_command"},
		}},
	}})
	if err != nil {
		t.Fatalf("追加 def 失败: %v", err)
	}
	// 首轮请求变更类工具、次轮散文（协议违规）——守卫应拒绝重跑。
	mock := &loopMutatingMock{inner: llm.WithProseReply()}
	r := NewRunner(reg, nil, llm.NewStaticRouter(mock))
	r.WithBuiltinRegistry(map[string]tool.BaseTool{"run_chaos_command": loopNamedTool{name: "run_chaos_command"}})
	req := baseReq("test/loop-mutating")
	var retried int
	req.OnRetryAttempt = func(reason string) { retried++ }
	_, err = r.Run(t.Context(), req)
	if err == nil {
		t.Fatal("已执行变更工具的协议违规应直接失败（不重跑）")
	}
	if strings.Contains(err.Error(), "已重试 1 次") {
		t.Fatalf("变更守卫应拒绝整体重试: %v", err)
	}
	if retried != 0 {
		t.Fatalf("守卫拦截时不得回调 OnRetryAttempt，got %d", retried)
	}
}

// loopNamedTool 带名只读执行桩（Info().Name 可控；InvokableRun 回显）。
type loopNamedTool struct{ name string }

func (t loopNamedTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: t.name,
		Desc: "只读执行桩",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"cmd": {Type: schema.String, Desc: "命令", Required: true},
		}),
	}, nil
}

func (t loopNamedTool) InvokableRun(_ context.Context, args string, _ ...tool.Option) (string, error) {
	return "ran:" + args, nil
}

// loopMutatingMock 首轮请求 run_chaos_command、次轮转 inner（散文）——
// 钉「变更守卫拒绝协议重试」的脚本桩。
type loopMutatingMock struct {
	inner *llm.MockChatModel
	calls int
}

func (m *loopMutatingMock) scriptRound(ctx context.Context, in []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	m.calls++
	if m.calls == 1 {
		return &schema.Message{Role: schema.Assistant, ToolCalls: []schema.ToolCall{{
			ID:   "mutc-1",
			Type: "function",
			Function: schema.FunctionCall{
				Name:      "run_chaos_command",
				Arguments: `{"cmd":"uptime"}`,
			},
		}}}, nil
	}
	return m.inner.Generate(ctx, in, opts...)
}

func (m *loopMutatingMock) Generate(ctx context.Context, in []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	return m.scriptRound(ctx, in, opts...)
}

func (m *loopMutatingMock) Stream(ctx context.Context, in []*schema.Message, opts ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := m.scriptRound(ctx, in, opts...)
	if err != nil {
		return nil, err
	}
	sr, sw := schema.Pipe[*schema.Message](1)
	sw.Send(msg, nil)
	sw.Close()
	return sr, nil
}

func (m *loopMutatingMock) WithTools(_ []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	return m, nil
}
