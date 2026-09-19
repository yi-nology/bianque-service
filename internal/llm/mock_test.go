package llm

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	"git.enjoye.top/enjoydream/bianque/internal/engine/executors"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
)

// mock 模型必须携带思考内容（ReasoningContent）：agentrun 仅在消息含该字段时发布
// reasoning 事件——缺失会让 mock 演示模式下控制台"思维流"永远停在空态（实弹 2026-09-09）。
func TestMockCarriesReasoningContent(t *testing.T) {
	m := NewMockChatModel()
	ctx := context.Background()
	in := []*schema.Message{{Role: schema.User, Content: "目标机：localhost\n案例：c1 / 会话：s1\n委派指令：健康自检两步"}}

	gen, err := m.Generate(ctx, in)
	if err != nil {
		t.Fatalf("Generate 失败: %v", err)
	}
	if strings.TrimSpace(gen.ReasoningContent) == "" {
		t.Fatal("Generate 返回消息缺少 ReasoningContent，mock 模式思维流将无数据")
	}
	// 思考内容不得污染正文（正文只允许协议 JSON / 指定回复）
	if strings.Contains(gen.Content, "【任务解析】") {
		t.Fatalf("思考内容泄漏进正文: %.80s", gen.Content)
	}

	sr, err := m.Stream(ctx, in)
	if err != nil {
		t.Fatalf("Stream 失败: %v", err)
	}
	msg, err := sr.Recv()
	if err != nil {
		t.Fatalf("Stream Recv 失败: %v", err)
	}
	if strings.TrimSpace(msg.ReasoningContent) == "" {
		t.Fatal("Stream 返回消息缺少 ReasoningContent")
	}
	if _, err := sr.Recv(); err != io.EOF {
		t.Fatalf("Stream 应在单条消息后收口，got: %v", err)
	}
}

// 连续多次推理的叙事应随轮次递进（全量回放时思维流每条各不相同，演示可信）。
func TestMockReasoningVariesPerCall(t *testing.T) {
	m := NewMockChatModel()
	ctx := context.Background()
	in := []*schema.Message{{Role: schema.User, Content: "委派指令：健康自检两步"}}
	first, err := m.Generate(ctx, in)
	if err != nil {
		t.Fatalf("Generate 失败: %v", err)
	}
	second, err := m.Generate(ctx, in)
	if err != nil {
		t.Fatalf("Generate 失败: %v", err)
	}
	if first.ReasoningContent == second.ReasoningContent {
		t.Fatal("两次推理的 ReasoningContent 完全相同，思维流回放观感失真")
	}
}

// mock 标记嗅探分派：【结论合议】/【专项诊断】前缀分别路由到合议/专项固定回复；
// 无标记输入必须保持默认回复逐字节不变（全仓 e2e 回归基准）。
func TestMockMarkerDispatch(t *testing.T) {
	m := &MockChatModel{}
	t.Setenv("BQ_MOCK_SPECIALIST_LOW", "1")
	low := m.render(msgs("【专项诊断】内存维度专项检查：负载高"))
	if !strings.Contains(low, `"confidence":"low"`) || !strings.Contains(low, "证据不足") {
		t.Fatalf("专项低置信变体未生效或缺诚实信号措辞: %s", low)
	}
	t.Setenv("BQ_MOCK_VERDICT", `{"agent_name":"workflow/verdict-judge","confidence":"low","verdicts":[{"agent":"a","stance":"reject"}]}`)
	v := m.render(msgs("【结论合议】以下是…"))
	if !strings.Contains(v, `"stance":"reject"`) {
		t.Fatalf("BQ_MOCK_VERDICT 覆写未生效: %s", v)
	}
	if m.render(msgs("普通诊断输入")) != MockReplyText() {
		t.Fatal("无标记输入必须保持默认回复逐字节不变")
	}
}

func msgs(text string) []*schema.Message {
	return []*schema.Message{{Role: schema.User, Content: text}}
}

// 工厂产品必须同样吃到标记嗅探：生产装配（router.go mock 分支）返回的就是
// NewMockChatModel()，若工厂设了非 nil Reply，render 会短路——分派在 BQ_LLM_MOCK=1
// 的 e2e 二进制里沦为死代码，Task 12 脚本场景会静默失效。此测试锁死该路径。
func TestMockFactoryMarkerDispatch(t *testing.T) {
	m := NewMockChatModel()
	t.Setenv("BQ_MOCK_SPECIALIST_LOW", "1")
	low := m.render(msgs("【专项诊断】内存维度专项检查：负载高"))
	if !strings.Contains(low, `"confidence":"low"`) || !strings.Contains(low, "证据不足") {
		t.Fatalf("工厂产品的专项低置信变体未生效: %s", low)
	}
	if m.render(msgs("普通诊断输入")) != MockReplyText() {
		t.Fatal("工厂产品对无标记输入必须保持默认回复逐字节不变")
	}
}

// withMockReplyEnv 置位环境变量并刷新包级 mockReply。先注册 Cleanup（LIFO 末位执行）：
// 等 t.Setenv 先还原环境，再复位包级 mockReply——顺序反了会把夹具回复泄漏给后续测试。
func withMockReplyEnv(t *testing.T, key, val string) {
	t.Cleanup(ResetMockReply)
	t.Setenv(key, val)
	ResetMockReply()
}

// BQ_MOCK_FORCE_APPROVAL 强制审批夹具（huginn 黑盒矩阵 2026-09-19 T1）：回复必须是
// 通过协议校验的可执行方案——治理链黑盒验收的根基是夹具本身合法。
func TestMockForceApprovalFixture(t *testing.T) {
	cases := []struct {
		env         string
		requestType string
		risk        string
	}{
		{"1", "restart", "medium"},
		{"4", "delete", "high"},
	}
	for _, tc := range cases {
		withMockReplyEnv(t, "BQ_MOCK_FORCE_APPROVAL", tc.env)
		var r protocol.Report
		if err := json.Unmarshal([]byte(MockReplyText()), &r); err != nil {
			t.Fatalf("env=%s 夹具回复非法 JSON: %v", tc.env, err)
		}
		if warns, err := r.Validate(); err != nil {
			t.Fatalf("env=%s 夹具回复过不了协议校验: %v（warns=%v）", tc.env, err, warns)
		}
		rec := r.Recommendation
		if rec == nil || rec.Action != "kill_and_restart" || !rec.RequiresExecution || !rec.RequiresApproval {
			t.Fatalf("env=%s 夹具方案缺执行/审批语义: %+v", tc.env, rec)
		}
		if r.RequestType != tc.requestType || r.Risk != tc.risk {
			t.Fatalf("env=%s request_type/risk = %s/%s, want %s/%s", tc.env, r.RequestType, r.Risk, tc.requestType, tc.risk)
		}
		// heal-plan（approval_subject）铁律：可执行动作必须 decision=pending_approval。
		if r.Decision != protocol.DecisionPending {
			t.Fatalf("env=%s 夹具 decision = %q, want pending_approval（approval_subject 铁律）", tc.env, r.Decision)
		}
		for i, st := range rec.Steps.Std() {
			if dangerous := executors.ScreenSteps([]string{st}); len(dangerous) > 0 {
				t.Fatalf("env=%s 步骤 steps[%d] 撞灾难命令黑名单，真执行路径不可用: %v", tc.env, i, dangerous)
			}
		}
	}
}

// BQ_MOCK_PLAN 显式方案优先于强制审批开关（显式夹具是更精确的意图）。
// 只锁启动装配路径（mockPlanFromEnv）：ResetMockReply 恢复的「默认」含 force 夹具但
// 不重放 BQ_MOCK_PLAN——后者是进程启动装配语义，复位不重放为存量行为。
func TestMockForceApprovalYieldsToMockPlan(t *testing.T) {
	t.Setenv("BQ_MOCK_FORCE_APPROVAL", "1")
	t.Setenv("BQ_MOCK_PLAN", `{"agent_name":"plan-fixture"}`)
	if got := mockPlanFromEnv(); !strings.Contains(got, "plan-fixture") {
		t.Fatalf("启动装配时 BQ_MOCK_PLAN 须压过 BQ_MOCK_FORCE_APPROVAL: %.80s", got)
	}
}
