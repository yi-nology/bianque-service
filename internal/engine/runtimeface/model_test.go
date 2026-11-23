package runtimeface

import (
	"context"
	"testing"
	"time"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/yi-nology/goagent-kernel/contract"
	"github.com/yi-nology/goagent-kernel/roundguard"

	"github.com/yi-nology/goagent-runtime/agentloop"
	"github.com/yi-nology/goagent-runtime/chat"
	"github.com/yi-nology/goagent-runtime/pipeline"
	"github.com/yi-nology/goagent-runtime/storage"

	"github.com/oekit/pkg/errors"
)

// fakeToolModel 脚本化 eino 模型：第一轮请求工具调用，第二轮终答；
// 记录绑定的工具面与入参历史（断言 ToolSpec→ToolInfo 转换与消息映射）。
type fakeToolModel struct {
	calls  int
	bound  []*schema.ToolInfo
	lastIn []*schema.Message
}

func (f *fakeToolModel) Generate(_ context.Context, input []*schema.Message, _ ...einomodel.Option) (*schema.Message, error) {
	f.calls++
	f.lastIn = input
	if f.calls == 1 {
		return &schema.Message{Role: schema.Assistant, ToolCalls: []schema.ToolCall{{
			ID:   "tc-1",
			Type: "function",
			Function: schema.FunctionCall{
				Name:      "echo",
				Arguments: `{"text":"hi"}`,
			},
		}}}, nil
	}
	return &schema.Message{Role: schema.Assistant, Content: "终答"}, nil
}

// Stream 桩（BaseChatModel 双方法纪律；适配层只走 Generate）。
func (f *fakeToolModel) Stream(_ context.Context, _ []*schema.Message, _ ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, errors.New("fakeToolModel: 不支持流式（适配层只走 Generate）")
}

func (f *fakeToolModel) WithTools(tools []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	f.bound = tools
	return f, nil
}

// plainModel 只有 Generate/Stream、无 WithTools（非 ToolCallingChatModel）。
type plainModel struct{}

func (plainModel) Generate(_ context.Context, _ []*schema.Message, _ ...einomodel.Option) (*schema.Message, error) {
	return &schema.Message{Role: schema.Assistant, Content: "x"}, nil
}

func (plainModel) Stream(_ context.Context, _ []*schema.Message, _ ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, errors.New("plainModel: 不支持流式")
}

// TestEinoModelDrivesAgentLoop 面1 机制证明：eino 模型面经 EinoModel 适配后
// 驱动 agentloop——工具请求 → pipeline 执行 → 回填 → 终答，全链成功；
// 工具入参原样到达 handler；ToolSpec 的 Parameters 原文解析成 eino 参数模式。
func TestEinoModelDrivesAgentLoop(t *testing.T) {
	ctx := context.Background()
	mem := storage.NewMem()
	var gotArgs string
	pipe, err := pipeline.New(mem.Effects(), time.Minute, []pipeline.Tool{{
		Name:        "echo",
		Description: "回显入参",
		Parameters:  []byte(`{"type":"object","properties":{"text":{"type":"string"}}}`),
		Safe:        true,
		Handler: func(_ context.Context, args []byte) (string, error) {
			gotArgs = string(args)
			return "echoed:" + string(args), nil
		},
	}})
	if err != nil {
		t.Fatalf("建管线失败: %v", err)
	}
	fm := &fakeToolModel{}
	loop, err := agentloop.New(agentloop.Config{
		Model:  NewEinoModel(fm),
		Tools:  pipe,
		Store:  mem.Checkpoints(),
		Budget: roundguard.Budget{MaxRounds: 4},
	})
	if err != nil {
		t.Fatalf("建循环失败: %v", err)
	}

	res, err := loop.Run(ctx, "sess-rtface", "测试")
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	if res.Status != contract.StatusSucceeded {
		t.Fatalf("应 succeeded，got %s", res.Status)
	}
	if res.ToolCalls != 1 {
		t.Fatalf("工具应恰执行 1 次，got %d", res.ToolCalls)
	}
	if gotArgs != `{"text":"hi"}` {
		t.Fatalf("工具入参应原样到达，got %q", gotArgs)
	}
	// 工具面转换：ToolSpec → ToolInfo（名称/描述/参数模式解析）。
	if len(fm.bound) != 1 {
		t.Fatalf("应绑定 1 个工具面，got %d", len(fm.bound))
	}
	if fm.bound[0].Name != "echo" || fm.bound[0].Desc != "回显入参" {
		t.Fatalf("工具面转换错: %+v", fm.bound[0])
	}
	if fm.bound[0].ParamsOneOf == nil {
		t.Fatal("Parameters 原文应解析成 ParamsOneOf")
	}
	// 第二轮入参历史：tool 回填消息带 ToolName（从 assistant 调用反查）。
	if len(fm.lastIn) == 0 {
		t.Fatal("模型入参历史为空")
	}
	var sawToolMsg bool
	for _, m := range fm.lastIn {
		if m.Role == schema.Tool {
			sawToolMsg = true
			if m.ToolCallID != "tc-1" || m.ToolName != "echo" {
				t.Fatalf("tool 消息映射错: call_id=%q name=%q", m.ToolCallID, m.ToolName)
			}
		}
	}
	if !sawToolMsg {
		t.Fatal("第二轮入参历史里应有 tool 回填消息")
	}
}

// TestToEinoMessagesRoles 角色与工具调用映射（含未知角色 fail-closed）。
func TestToEinoMessagesRoles(t *testing.T) {
	out, err := toEinoMessages([]chat.Message{
		{Role: chat.RoleSystem, Content: "sys"},
		{Role: chat.RoleUser, Content: "hi"},
		{Role: chat.RoleAssistant, Content: "", ToolCalls: []chat.ToolCall{
			{ID: "c1", Name: "echo", Arguments: `{"a":1}`},
		}},
		{Role: chat.RoleTool, Content: "ok", ToolCallID: "c1"},
	})
	if err != nil {
		t.Fatalf("转换失败: %v", err)
	}
	wantRoles := []schema.RoleType{schema.System, schema.User, schema.Assistant, schema.Tool}
	for i, r := range wantRoles {
		if out[i].Role != r {
			t.Fatalf("第 %d 条角色应 %v，got %v", i, r, out[i].Role)
		}
	}
	if len(out[2].ToolCalls) != 1 || out[2].ToolCalls[0].Function.Name != "echo" ||
		out[2].ToolCalls[0].Function.Arguments != `{"a":1}` {
		t.Fatalf("assistant 工具调用映射错: %+v", out[2].ToolCalls)
	}
	if out[3].ToolName != "echo" {
		t.Fatalf("tool 消息 ToolName 应反查为 echo，got %q", out[3].ToolName)
	}
	if _, err := toEinoMessages([]chat.Message{{Role: "bogus"}}); err == nil {
		t.Fatal("未知角色必须 fail-closed")
	}
}

// TestChatWithoutToolSupport 非 ToolCallingChatModel 拿到工具请求必须报错
// （fail-closed：不静默降级成无工具调用——那会让模型以为工具不存在）。
func TestChatWithoutToolSupport(t *testing.T) {
	_, err := NewEinoModel(plainModel{}).Chat(context.Background(), chat.ChatRequest{
		Messages: []chat.Message{{Role: chat.RoleUser, Content: "hi"}},
		Tools:    []chat.ToolSpec{{Name: "echo"}},
	})
	if err == nil {
		t.Fatal("不支持工具的模型收到工具请求必须报错")
	}
}
