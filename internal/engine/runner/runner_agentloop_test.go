package runner

import (
	"context"
	"errors"
	"strings"
	"testing"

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

// TestRunAgentLoopPath 面1b 主用例（批668）：UseAgentLoop=true 请求 loop
// 路径——OnAgentLoop 显形走了哪条路；走了 loop（used=true）时报告仍与
// agentrun 路径同口径（协议校验过的合规报告）。
func TestRunAgentLoopPath(t *testing.T) {
	mock := &loopMock{inner: llm.NewMockChatModel()}
	r := loopRunner(t, mock)
	req := baseReq("platform/ask-ops")
	req.UseAgentLoop = true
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
	req.UseAgentLoop = true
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
