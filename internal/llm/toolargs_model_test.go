package llm

// ToolArgsModel 出站工具参数规范化语义（批711，D14）：空/截断/非对象 arguments
// 收敛为 "{}"（网关三类 400 的唯一放行形）、合法对象原样放行、copy-on-write
// 不改写调用方历史、WithTools 派生沿用同一语义（工具轮次绕过=D14 旁路复发）。

import (
	"context"
	"errors"
	"testing"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// fakeWireModel 捕获出站消息的内层桩。
type fakeWireModel struct {
	got []*schema.Message
}

func (f *fakeWireModel) Generate(_ context.Context, in []*schema.Message, _ ...einomodel.Option) (*schema.Message, error) {
	f.got = in
	return &schema.Message{Content: "ok"}, nil
}

func (f *fakeWireModel) Stream(_ context.Context, _ []*schema.Message, _ ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, errors.New("stream not implemented in fake")
}

func (f *fakeWireModel) WithTools([]*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) { return f, nil }

func TestWireJSONObject(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{`{"a":1}`, true},
		{`  {"todos":[]}  `, true},   // 合法对象带空白：Trim 后放行
		{"", false},                  // 空串（omitempty 吞键 → 网关 jinja2 TypeError）
		{"   ", false},               // 纯空白同空串
		{`{"todos":[`, false},        // finish_reason=length 截断的半截 JSON
		{`garbage`, false},           // 非法 JSON
		{`[1,2]`, false},             // 合法但非对象 → 网关「must be a JSON object」
		{`5`, false},                 // 标量
		{`null`, false},              // null
		{`"str"`, false},             // 字符串
	}
	for _, c := range cases {
		if got := wireJSONObject(c.in); got != c.want {
			t.Errorf("wireJSONObject(%q)=%v want %v", c.in, got, c.want)
		}
	}
}

// TestNormalizeToolArgsRewritesBadArgs 三类网关 400 形态收敛为 "{}"，合法对象原样。
func TestNormalizeToolArgsRewritesBadArgs(t *testing.T) {
	in := []*schema.Message{
		{Role: schema.User, Content: "hi"},
		{Role: schema.Assistant, ToolCalls: []schema.ToolCall{
			{ID: "c1", Type: "function", Function: schema.FunctionCall{Name: "todo_plan", Arguments: ""}},
			{ID: "c2", Type: "function", Function: schema.FunctionCall{Name: "echo", Arguments: `{"a":1}`}},
			{ID: "c3", Type: "function", Function: schema.FunctionCall{Name: "echo", Arguments: `{"x":`}},
			{ID: "c4", Type: "function", Function: schema.FunctionCall{Name: "echo", Arguments: `[1]`}},
		}},
	}
	out := normalizeToolArgs(in)
	got := out[1].ToolCalls
	if got[0].Function.Arguments != "{}" {
		t.Errorf("空参数应收敛为 {}，got %q", got[0].Function.Arguments)
	}
	if got[1].Function.Arguments != `{"a":1}` {
		t.Errorf("合法对象应原样，got %q", got[1].Function.Arguments)
	}
	if got[2].Function.Arguments != "{}" || got[3].Function.Arguments != "{}" {
		t.Errorf("截断/非对象应收敛为 {}，got %q %q", got[2].Function.Arguments, got[3].Function.Arguments)
	}
	if out[0] != in[0] {
		t.Error("未改写的消息应共享原指针（零分配路径）")
	}
}

// TestNormalizeToolArgsCopyOnWrite 调用方历史绝不被原地改写——agentrun 持有的
// 历史切片若被装饰器就地改，同一份历史并发回放会读到半改写状态。
func TestNormalizeToolArgsCopyOnWrite(t *testing.T) {
	orig := &schema.ToolCall{ID: "c1", Type: "function",
		Function: schema.FunctionCall{Name: "todo_plan", Arguments: ""}}
	in := []*schema.Message{
		{Role: schema.Assistant, ToolCalls: []schema.ToolCall{*orig}},
	}
	out := normalizeToolArgs(in)
	if out[0] == in[0] {
		t.Fatal("含坏参数的消息必须克隆（不能原地改）")
	}
	if in[0].ToolCalls[0].Function.Arguments != "" {
		t.Errorf("调用方历史被改写了: %q", in[0].ToolCalls[0].Function.Arguments)
	}
	if out[0].ToolCalls[0].Function.Arguments != "{}" {
		t.Errorf("克隆体应已收敛: %q", out[0].ToolCalls[0].Function.Arguments)
	}
	// 全量合法 → 原样返回同一切片（零分配）。
	ok := []*schema.Message{{Role: schema.Assistant, ToolCalls: []schema.ToolCall{
		{ID: "c1", Function: schema.FunctionCall{Name: "t", Arguments: `{"a":1}`}},
	}}}
	if got := normalizeToolArgs(ok); len(got) != 1 || got[0] != ok[0] {
		t.Error("全量合法时应原样返回同一消息指针")
	}
}

// TestToolArgsModelGenerateNormalizes 出站 Generate 前收敛坏参数。
func TestToolArgsModelGenerateNormalizes(t *testing.T) {
	inner := &fakeWireModel{}
	m := NewToolArgsModel(inner)
	_, err := m.Generate(context.Background(), []*schema.Message{
		{Role: schema.Assistant, ToolCalls: []schema.ToolCall{
			{ID: "c1", Function: schema.FunctionCall{Name: "todo_plan", Arguments: ""}},
		}},
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(inner.got) != 1 || inner.got[0].ToolCalls[0].Function.Arguments != "{}" {
		t.Fatalf("内层应收到收敛后的 {}，got %+v", inner.got)
	}
}

// TestToolArgsModelWithToolsKeepsNormalization 派生链沿用规范化——每轮 ReAct 都
// 重新 WithTools，派生丢层 = 工具轮次（恰是带 tool_call 历史的轮次）绕过修复，
// D14 从旁路复发（同批676 RetryModel 派生丢配置的钉法）。
func TestToolArgsModelWithToolsKeepsNormalization(t *testing.T) {
	inner := &fakeWireModel{}
	derived, err := NewToolArgsModel(inner).WithTools([]*schema.ToolInfo{{Name: "t"}})
	if err != nil {
		t.Fatalf("WithTools: %v", err)
	}
	if _, err := derived.Generate(context.Background(), []*schema.Message{
		{Role: schema.Assistant, ToolCalls: []schema.ToolCall{
			{ID: "c1", Function: schema.FunctionCall{Name: "todo_plan", Arguments: ""}},
		}},
	}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(inner.got) != 1 || inner.got[0].ToolCalls[0].Function.Arguments != "{}" {
		t.Fatalf("派生实例应沿用规范化，got %+v", inner.got)
	}
}
