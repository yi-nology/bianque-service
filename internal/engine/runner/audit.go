package runner

import (
	"github.com/cloudwego/eino/components/tool"

	policy "git.enjoye.top/enjoydream/bianque/internal/engine/policy"
)

// WithAuditGate 工具审计装饰器已沉淀 agentkit/policy（v0.9.6），经 policy 薄转发
// 维持本包与 scheduler/plan.go 调用点稳定；裁决与留痕语义见 agentkit/policy。
func WithAuditGate(g *policy.Gate, op policy.Op, onAudit func(policy.Op, policy.Decision), t tool.InvokableTool) tool.InvokableTool {
	return policy.WithAuditGate(g, op, onAudit, t)
}
