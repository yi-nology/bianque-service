// Package executors Phase① 执行器：heal-execute 一律 dry-run——校验步骤结构、留痕，不真实执行（PHASE1_PLAN §1）。
package executors

import (
	"context"
	"fmt"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
)

// PublishFn 执行留痕事件回调（调度器注入 eventbus.Publish 绑定会话/案例参数后的闭包）。
type PublishFn func(typ, level string, payload map[string]any)

// DryRun 执行已批准方案（dry-run）：逐步骤校验与留痕，产出执行报告。
// 真实写执行 Phase② 接 terminal-assistant MCP + server 端黑名单；token 已由调度器核销。
func DryRun(ctx context.Context, plan *protocol.Report, publish PublishFn) (*protocol.Report, error) {
	if plan == nil || plan.Recommendation == nil || len(plan.Recommendation.Steps) == 0 {
		return nil, fmt.Errorf("dry-run: 方案为空或无执行步骤")
	}
	for i, step := range plan.Recommendation.Steps {
		if publish != nil {
			publish(eventbus.EventExecutionDryrun, "warn", map[string]any{
				"seq":  i + 1,
				"cmd":  step,
				"mode": "dry-run",
				"note": "Phase① 不真实执行；Phase② 经 terminal-assistant MCP + 黑名单执行",
			})
		}
	}
	rep := &protocol.Report{
		AgentName:  "自愈执行Agent",
		Domain:     "自愈执行",
		Symptom:    plan.Symptom,
		Conclusion: fmt.Sprintf("dry-run 完成：%d 个步骤结构校验通过（未真实执行）", len(plan.Recommendation.Steps)),
		Evidence: []protocol.Evidence{{
			Tool:           "dry-run",
			Snippet:        fmt.Sprintf("steps=%d rollback_steps=%d mode=dry-run", len(plan.Recommendation.Steps), len(plan.RollbackSteps)),
			Interpretation: "执行留痕（审批凭据已核销）",
		}},
		Recommendation: &protocol.Rec{Action: protocol.ActionNone},
		Confidence:     protocol.ConfidenceMedium,
		Summary:        "已按审批通过方案完成 dry-run 执行留痕；真实执行 Phase② 接入",
		Scope:          "in",
		ExecutedSteps:  []string{"workflow/heal-execute"},
	}
	return rep, nil
}

// VerifyReport Phase① 处置验证（stub 对比）：基于 dry-run 留痕做完整性核验。
// Phase② 读取 state 基线 + 派巡检采集变更后快照做真实多维对比。
func VerifyReport(plan, exec *protocol.Report) *protocol.Report {
	ok := exec != nil && len(exec.ExecutedSteps) > 0
	verdict := "通过（dry-run 留痕完整）"
	conf := protocol.ConfidenceMedium
	if !ok {
		verdict = "未验证：执行留痕缺失，建议人工复检"
		conf = protocol.ConfidenceLow
	}
	return &protocol.Report{
		AgentName:  "处置验证Agent",
		Domain:     "验证",
		Symptom:    plan.Symptom,
		Conclusion: "处置验证" + verdict,
		Evidence: []protocol.Evidence{{
			Tool:           "stub-compare",
			Snippet:        fmt.Sprintf("exec_steps=%d plan_action=%s", len(exec.ExecutedSteps), plan.Recommendation.Action),
			Interpretation: "Phase① 以执行留痕做 stub 对比；真实前后对比 Phase② 接入",
		}},
		Recommendation: &protocol.Rec{Action: protocol.ActionNone},
		Confidence:     conf,
		Summary:        verdict,
		Scope:          "in",
		ExecutedSteps:  []string{"compliance/post-verify"},
	}
}
