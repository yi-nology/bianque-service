package scheduler

import (
	"fmt"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
)

// Aggregate N→1 聚合（PHASE1_PLAN §4.4/AGENTS 报告协议）：
// evidence 透传合并下游条目（保留 snippet 原样、不二次提炼）；confidence 取最低；executed_steps 汇总。
func Aggregate(parentSlug string, reports []protocol.Report) protocol.Report {
	agg := protocol.Report{
		AgentName:  parentSlug,
		Domain:     "故障诊断",
		Symptom:    "",
		Conclusion: "",
		Evidence:   nil,
		Confidence: protocol.ConfidenceHigh,
		Scope:      "in",
	}
	var conclusions, impacts, summaries []string
	rank := map[string]int{protocol.ConfidenceHigh: 3, protocol.ConfidenceMedium: 2, protocol.ConfidenceLow: 1}
	seen := map[string]bool{}

	for _, r := range reports {
		// evidence 透传（不二次提炼）。
		agg.Evidence = append(agg.Evidence, r.Evidence...)
		// executed_steps 汇总（含子 agent 自身 slug）。
		agg.ExecutedSteps = append(agg.ExecutedSteps, r.ExecutedSteps...)
		if r.AgentName != "" && !seen[r.AgentName] {
			seen[r.AgentName] = true
		}
		if r.Conclusion != "" {
			conclusions = append(conclusions, fmt.Sprintf("[%s] %s", r.AgentName, r.Conclusion))
		}
		if r.Impact != "" {
			impacts = append(impacts, fmt.Sprintf("[%s] %s", r.AgentName, r.Impact))
		}
		if r.Summary != "" {
			summaries = append(summaries, r.Summary)
		}
		if r.Risk != "" {
			agg.Risk = joinNonEmpty(agg.Risk, r.Risk, "；")
		}
		if rank[r.Confidence] < rank[agg.Confidence] {
			agg.Confidence = r.Confidence
		}
		// 取第一个可执行建议（Phase①：单执行建议，Phase② 多建议合并策略）。
		if agg.Recommendation == nil && r.Recommendation != nil &&
			r.Recommendation.Action != protocol.ActionNone && r.Recommendation.RequiresApproval {
			cp := *r.Recommendation
			agg.Recommendation = &cp
			agg.RequestType = r.RequestType
			agg.Rollback = r.Rollback
			agg.RollbackSteps = r.RollbackSteps
		}
	}
	_ = seen
	agg.Conclusion = strings.Join(conclusions, "；")
	agg.Impact = strings.Join(impacts, "；")
	agg.Summary = strings.Join(summaries, "；")
	return agg
}

func joinNonEmpty(a, b, sep string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return a + sep + b
}

// StubReport 占位专家固定报告（kind=stub，验证派发与协议往返；Phase② 替换真实实现）。
func StubReport(defName, domain string) protocol.Report {
	return protocol.Report{
		AgentName:  defName,
		Domain:     domain,
		Symptom:    "检测对象：未知。占位专家（stub）——本域诊断能力 Phase② 上线。",
		Conclusion: "该域专家为占位 stub，未产出真实结论",
		Evidence: []protocol.Evidence{{
			Tool:           "stub",
			Snippet:        "stub confidence=low domain=" + domain,
			Interpretation: "占位报告，用于验证派发与报告协议往返",
		}},
		Recommendation: &protocol.Rec{Action: protocol.ActionNone},
		Confidence:     protocol.ConfidenceLow,
		Summary:        "占位专家：本域真实诊断 Phase② 接入",
		Scope:          "in",
	}
}
