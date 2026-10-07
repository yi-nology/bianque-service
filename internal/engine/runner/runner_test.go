package runner

import (
	"errors"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

func testRunner(t *testing.T, mock *llm.MockChatModel) *Runner {
	t.Helper()
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatalf("注册表加载失败: %v", err)
	}
	return NewRunner(reg, nil, llm.NewStaticRouter(mock))
}

func baseReq(slug string) RunRequest {
	return RunRequest{
		AgentSlug:   slug,
		CaseID:      "0907-a1b2",
		SessionID:   "sess-0907-x1y2z3",
		Instruction: "检查本机内存状态",
		Host:        "localhost",
	}
}

// R1 mock 合规报告 → 返回校验通过的报告。
func TestRunMockValidReport(t *testing.T) {
	r := testRunner(t, llm.NewMockChatModel())
	report, err := r.Run(t.Context(), baseReq("platform/ask-ops"))
	if err != nil {
		t.Fatalf("mock 运行失败: %v", err)
	}
	if report.AgentName == "" || report.Confidence != protocol.ConfidenceHigh {
		t.Fatalf("报告不完整: %+v", report)
	}
}

// R2 协议违规（执行类缺审批）→ 拦截不传递，报错含违规语义。
func TestRunViolationIntercepted(t *testing.T) {
	r := testRunner(t, llm.WithViolationReply())
	_, err := r.Run(t.Context(), baseReq("platform/ask-ops"))
	if err == nil || !strings.Contains(err.Error(), "拦截不传递") {
		t.Fatalf("违规输出应被拦截, got: %v", err)
	}
}

// R3 散文回复 → 重试 1 次后报 ErrNotReport（降级路径）。
func TestRunProseFailsAfterRetry(t *testing.T) {
	r := testRunner(t, llm.WithProseReply())
	_, err := r.Run(t.Context(), baseReq("platform/ask-ops"))
	if !errors.Is(err, ErrUnwrap(err)) || !strings.Contains(err.Error(), "已重试 1 次") {
		t.Fatalf("散文回复应在重试后报错, got: %v", err)
	}
	if !strings.Contains(err.Error(), "统一报告") {
		t.Fatalf("错误应含协议语义, got: %v", err)
	}
}

// ErrUnwrap 提取链路最内层 error（测试辅助，验证错误链存在）。
func ErrUnwrap(err error) error {
	for errors.Unwrap(err) != nil {
		err = errors.Unwrap(err)
	}
	return err
}

// R4 approval_subject 铁律：给出可执行动作却缺 pending 决策 → 拦截（运行时强化；
// action=none 的"无可执行动作"结论不要求审批态）。
func TestApprovalSubjectEnforced(t *testing.T) {
	llm.SetMockReply(`{"agent_name":"自愈方案Agent","domain":"自愈方案","symptom":"检测对象：localhost。x。",` +
		`"conclusion":"需 kill pid=9","recommendation":{"action":"kill_and_restart","steps":["kill -9 9"],` +
		`"requires_approval":true},"confidence":"medium","summary":"s","scope":"in"}`)
	defer llm.ResetMockReply()

	r := testRunner(t, llm.NewMockChatModel())
	_, err := r.Run(t.Context(), baseReq("workflow/heal-plan"))
	if err == nil || !strings.Contains(err.Error(), "approval_subject") {
		t.Fatalf("可执行动作缺审批决策应被拦截, got: %v", err)
	}
}

// R4b approval_subject 合规路径：heal-plan 输出 pending_approval + requires_approval=true → 通过。
func TestApprovalSubjectCompliant(t *testing.T) {
	llm.SetMockReply(`{"agent_name":"自愈方案Agent","domain":"自愈方案","symptom":"检测对象：localhost（本机）。OOM。",` +
		`"conclusion":"需重启异常进程（pid=1234）",` +
		`"recommendation":{"action":"kill_and_restart","steps":["kill -9 1234","systemctl restart java"],` +
		`"requires_execution":true,"requires_approval":true},` +
		`"request_type":"kill","risk":"短时业务中断","rollback":"重启同名服务恢复",` +
		`"rollback_steps":["systemctl restart java"],` +
		`"confidence":"medium","summary":"重启方案待审批","decision":"pending_approval","scope":"in"}`)
	defer llm.ResetMockReply()

	r := testRunner(t, llm.NewMockChatModel())
	report, err := r.Run(t.Context(), baseReq("workflow/heal-plan"))
	if err != nil {
		t.Fatalf("合规方案应通过: %v", err)
	}
	if report.Decision != protocol.DecisionPending || !report.Recommendation.RequiresApproval {
		t.Fatalf("审批决策丢失: %+v", report.Recommendation)
	}
}

// R5 协议 warn（超长 snippet）→ 通过 OnWarn 透出，不拦截。
func TestRunWarnsSurface(t *testing.T) {
	long := strings.Repeat("数据点", 68) + " err=1 pid=2" // >200 字符（204 rune）且含数据点
	llm.SetMockReply("%s", `{"agent_name":"mock-agent","domain":"mock","symptom":"检测对象：localhost。x。",`+
		`"conclusion":"ok","evidence":[{"tool":"mock","snippet":"`+long+`","interpretation":"i"}],`+
		`"confidence":"high","summary":"s","scope":"in"}`)
	defer llm.ResetMockReply()

	var got []string
	r := testRunner(t, llm.NewMockChatModel())
	req := baseReq("platform/ask-ops")
	req.OnWarn = func(warns []string) { got = warns }
	report, err := r.Run(t.Context(), req)
	if err != nil {
		t.Fatalf("warn 不应拦截: %v", err)
	}
	if len(got) == 0 || !strings.Contains(got[0], "超长") {
		t.Fatalf("期望超长 warn 透出, got: %v", got)
	}
	if report == nil {
		t.Fatal("报告应放行")
	}
}

// R6 engine/stub 节点不经 LLM 运行。
func TestEngineKindRefused(t *testing.T) {
	r := testRunner(t, llm.NewMockChatModel())
	if _, err := r.Run(t.Context(), baseReq("ops-scheduler")); err == nil {
		t.Fatal("engine 节点应拒绝 LLM 运行")
	}
}

// R7 未注册 slug 拒绝。
func TestUnregisteredSlug(t *testing.T) {
	r := testRunner(t, llm.NewMockChatModel())
	if _, err := r.Run(t.Context(), baseReq("workflow/ghost")); err == nil {
		t.Fatal("未注册 slug 应拒绝")
	}
}
