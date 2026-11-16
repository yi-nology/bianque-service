package runner

// 装饰链的两条**次序不变量**（批次五百八十四）：把「注释里的说法」落成可执行判据。
//
// 背景：AGENTS 曾有「identity/schema/audit 都是纯判定，可交给 guardset 一并求值」的
// 结论。实读后不成立——identity/schema 判的是**出参**（后置），schema 甚至不拒绝；
// 唯一前置判定是 audit，且它带副作用（留痕 + need_human 等人）。
//
// 本文件钉住 audit 的**前置性**：拒绝时工具一次都不许执行（它是「放不放行」的门，
// 不是事后注记）。identity 的后置性由 identity_test / identity_chain_test 的行为面兜住。

import (
	"context"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"github.com/oagentkit/toolgate/policy"
)

// countingTool 记录真实执行次数的工具桩。
type countingTool struct{ calls int }

func (t *countingTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: "danger"}, nil
}

func (t *countingTool) InvokableRun(_ context.Context, _ string, _ ...tool.Option) (string, error) {
	t.calls++
	return "EXECUTED", nil
}

// TestAuditGateDeniesBeforeExecution 审计门拒绝 ⇒ 工具**不执行**，且拒绝走结构化观察
// （不是 error）、留痕恰一次。
func TestAuditGateDeniesBeforeExecution(t *testing.T) {
	inner := &countingTool{}
	gate := policy.NewGate(&policy.Policy{Rules: []policy.Rule{{
		ID:      "t-deny",
		OpTypes: []string{string(policy.OpToolCall)},
		Tools:   []string{"danger"},
		Verdict: policy.VerdictDeny,
		Reason:  "测试拒绝",
	}}}, nil)

	audited := 0
	op := policy.Op{Type: policy.OpToolCall, Mode: policy.ModeAuto, Tool: "danger", Mutating: policy.Mutating(false)}
	w := WithAuditGate(gate, op, func(policy.Op, policy.Decision) { audited++ }, inner)

	out, err := w.InvokableRun(context.Background(), `{}`)
	if err != nil {
		t.Fatalf("策略拒绝应回结构化观察而非 error（error 会被当传输故障）: %v", err)
	}
	if inner.calls != 0 {
		t.Fatalf("审计门拒绝时工具不得执行，实际执行 %d 次", inner.calls)
	}
	if !strings.HasPrefix(out, policy.PolicyRejectedPrefix) {
		t.Fatalf("拒绝回包应带策略拒绝前缀 %q，实际 %q", policy.PolicyRejectedPrefix, out)
	}
	if audited != 1 {
		t.Fatalf("审计留痕应恰一次，实际 %d", audited)
	}
}

// TestAuditGateAllowsThenExecutes 放行档 ⇒ 工具执行恰一次（前置门不能把正常调用吃掉）。
func TestAuditGateAllowsThenExecutes(t *testing.T) {
	inner := &countingTool{}
	gate := policy.NewGate(&policy.Policy{Rules: []policy.Rule{{
		ID:      "t-allow",
		OpTypes: []string{string(policy.OpToolCall)},
		Tools:   []string{"danger"},
		Verdict: policy.VerdictAuto,
	}}}, nil)
	op := policy.Op{Type: policy.OpToolCall, Mode: policy.ModeAuto, Tool: "danger", Mutating: policy.Mutating(false)}
	w := WithAuditGate(gate, op, nil, inner)

	out, err := w.InvokableRun(context.Background(), `{}`)
	if err != nil {
		t.Fatalf("放行档不应报错: %v", err)
	}
	if out != "EXECUTED" || inner.calls != 1 {
		t.Fatalf("放行档应执行恰一次: out=%q calls=%d", out, inner.calls)
	}
}
