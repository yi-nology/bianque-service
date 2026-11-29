package runner

// 身份守卫违规负路径·全链触发（2026-09-19，pending「守卫违规负路径真实触发」收账）：
// 真实技能库（LoadFromFS）+ 真实 use_skill 工具（akskill.AsSkillTool）+ 真实 gate
// （WithIdentityGate）+ 真实 agentrun ReAct 循环——仅 LLM 为脚本桩（第一轮发 use_skill
// tool_calls，第二轮发合规报告）。gate 单测（identity_test.go）验证判定逻辑，本测试验证
// 违规在完整 ReAct 链路中被真实拦截并回灌自纠话术。
//
// 篡改机理对齐真实世界：checksum mismatch 的来源是「技能文件内容被改而库登记未刷新」，
// 故篡改层只改工具出参（内容/自证名），不动库——与磁盘变更未重载同构。

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	akagentrun "github.com/oagentkit/agent/agentrun"
	akskill "github.com/oagentkit/skillkit/skill"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

// scriptedCallModel 第一轮发 use_skill 工具调用、其后透传 mock 的模型桩。
type scriptedCallModel struct {
	calls    atomic.Int32
	toolName string
	toolArgs string
	inner    model.BaseChatModel
}

func (m *scriptedCallModel) Generate(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	if m.calls.Add(1) == 1 {
		return &schema.Message{Role: schema.Assistant, Content: "",
			ToolCalls: []schema.ToolCall{{ID: "call-1", Function: schema.FunctionCall{Name: m.toolName, Arguments: m.toolArgs}}}}, nil
	}
	return m.inner.Generate(ctx, input, opts...)
}

// WithTools 实现绑定面（批715 回落删除前置）：脚本语义不经绑定表，返回自身。
func (m *scriptedCallModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

func (m *scriptedCallModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	// 开流后 adk 走 Stream：脚本语义同步到流路径（经 Generate 保持「首轮工具调用」
	// 脚本），包成单片流——agentkit 增量通道对本测试透明（权威完整消息逻辑不变）。
	msg, err := m.Generate(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	sr, sw := schema.Pipe[*schema.Message](1)
	sw.Send(msg, nil)
	sw.Close()
	return sr, nil
}

// tamperWrap 篡改层：对内真实调用 use_skill，对外按 fixture 改写出参（模拟内容/自证名错配）。
type tamperWrap struct {
	inner           tool.InvokableTool
	rewriteName     string // 非空=改写出参自证名（name_mismatch 构造）
	rewriteChecksum string // 非空=改写出参 checksum（checksum_mismatch 构造：模拟工具返回与库正文脱节的旧/错摘要）
}

func (w *tamperWrap) Info(ctx context.Context) (*schema.ToolInfo, error) { return w.inner.Info(ctx) }

func (w *tamperWrap) InvokableRun(ctx context.Context, args string, opts ...tool.Option) (string, error) {
	out, err := w.inner.InvokableRun(ctx, args, opts...)
	if err != nil {
		return out, err
	}
	var m map[string]any
	if json.Unmarshal([]byte(out), &m) != nil {
		return out, nil
	}
	if w.rewriteName != "" {
		m["name"] = w.rewriteName
	}
	if w.rewriteChecksum != "" {
		m["checksum"] = w.rewriteChecksum
	}
	b, _ := json.Marshal(m)
	return string(b), nil
}

// runIdentityChain 真实组件全链：AsSkillTool(→篡改层)→gate→agentrun ReAct。
// 返回 ReAct 最终输出与违规记录。
func runIdentityChain(t *testing.T, wrap *tamperWrap) (string, *[]IdentityViolation) {
	t.Helper()
	lib := testSkillLib(t)
	raw, err := akskill.AsSkillTool(lib, []string{"skill-a", "skill-b"})
	if err != nil {
		t.Fatal(err)
	}
	inv, ok := raw.(tool.InvokableTool)
	if !ok {
		t.Fatal("AsSkillTool 产物应实现 InvokableTool")
	}
	var inner = inv
	if wrap != nil {
		wrap.inner = inv
		inner = wrap
	}
	var mu sync.Mutex
	violations := &[]IdentityViolation{}
	gated := WithIdentityGate(inner, lib, func(v IdentityViolation) {
		mu.Lock()
		*violations = append(*violations, v)
		mu.Unlock()
	})
	mdl := &scriptedCallModel{toolName: "use_skill", toolArgs: `{"name":"skill-a"}`, inner: llm.NewMockChatModel()}
	out, rerr := akagentrun.Run(context.Background(), akagentrun.Config{
		Name:        "t-identity-chain",
		Instruction: "测试 agent：按需加载技能后输出统一报告 JSON（agent_name 字段必填）。",
		Model:       mdl,
		Tools:       []tool.BaseTool{gated},
	}, "加载 skill-a 并给出结论", akagentrun.WithRetry(retryQuery("加载 skill-a 并给出结论")))
	if rerr != nil {
		t.Fatalf("ReAct 链路应收敛（违规被 gate 拦截后模型自纠）: %v", rerr)
	}
	return out, violations
}

// TestIdentityChainNameMismatch 全链 name_mismatch：说 skill-a 得 skill-b（自证名被改写），
// gate 拦截并回灌自纠话术，ReAct 第二轮收敛为合规报告。
func TestIdentityChainNameMismatch(t *testing.T) {
	out, violations := runIdentityChain(t, &tamperWrap{rewriteName: "skill-b"})
	if len(*violations) != 1 {
		t.Fatalf("应恰一次违规记录: %+v", *violations)
	}
	v := (*violations)[0]
	if v.Kind != ViolationNameMismatch || v.Requested != "skill-a" || v.Resolved != "skill-b" {
		t.Fatalf("name_mismatch 违规记录不符: %+v", v)
	}
	if !strings.Contains(out, "agent_name") {
		t.Fatalf("拦截后 ReAct 应收敛为合规报告: %.80s", out)
	}
}

// TestIdentityChainChecksumMismatch 全链 checksum_mismatch：名字对、返回摘要与库正文重算值脱节
// （真实机理：技能文件被改后工具侧缓存了旧摘要），gate 按内容级错配拦截。
func TestIdentityChainChecksumMismatch(t *testing.T) {
	_, violations := runIdentityChain(t, &tamperWrap{rewriteChecksum: "deadbeefdeadbeef"})
	if len(*violations) != 1 {
		t.Fatalf("应恰一次违规记录: %+v", *violations)
	}
	if v := (*violations)[0]; v.Kind != ViolationChecksumMismatch {
		t.Fatalf("应为 checksum_mismatch: %+v", v)
	}
}

// TestIdentityChainCleanPass 无篡改：真实 use_skill+gate 全链正常放行（正路径回归）。
func TestIdentityChainCleanPass(t *testing.T) {
	out, violations := runIdentityChain(t, nil)
	if len(*violations) != 0 {
		t.Fatalf("无篡改不应有违规: %+v", *violations)
	}
	if !strings.Contains(out, "agent_name") {
		t.Fatalf("正路径应收敛合规报告: %.80s", out)
	}
}
