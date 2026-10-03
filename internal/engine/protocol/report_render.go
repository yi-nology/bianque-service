package protocol

import (
	"fmt"
	"regexp"
	"strings"
)

// 报告 → Markdown 渲染（控制台/最终报告同一出口）。

// stepOrdinalRe 模型自带的步骤编号/列表前缀（"1. "、"2、"、"（3）"、"- "）——模型不总守
// 协议，Render 侧统一补号，不剥离会叠加成 "1. 1. xxx" 双编号。条件剥离：无前缀的步骤
// 原样保留，既有输出零漂移。
var stepOrdinalRe = regexp.MustCompile(`^(?:\d{1,3}[.、)）]|[（(]\d{1,3}[)）]|[-*+•])\s*`)

func stripStepOrdinal(s string) string {
	return strings.TrimSpace(stepOrdinalRe.ReplaceAllString(strings.TrimSpace(s), ""))
}

func Render(r *Report) string {
	var b strings.Builder
	title := r.AgentName
	if title == "" {
		title = "运维诊断报告"
	}
	fmt.Fprintf(&b, "## %s\n\n", title)
	if r.Symptom != "" {
		fmt.Fprintf(&b, "**现象**：%s\n\n", r.Symptom)
	}

	fmt.Fprintf(&b, "**结论**：%s\n\n", r.Conclusion)

	if len(r.Evidence) > 0 {
		b.WriteString("**证据要点**：\n\n")
		for _, ev := range r.Evidence {
			fmt.Fprintf(&b, "- [%s] %s", ev.Tool, ev.Interpretation)
			if ev.Snippet != "" {
				fmt.Fprintf(&b, "（关键行：%s）", flattenSnippet(ev.Snippet))
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}

	if r.Impact != "" {
		fmt.Fprintf(&b, "**影响范围**：%s\n\n", r.Impact)
	}

	if rec := r.Recommendation; rec != nil && rec.Action != ActionNone {
		fmt.Fprintf(&b, "**方案与下一步**（动作：%s）\n\n", rec.Action)
		for i, step := range rec.Steps {
			fmt.Fprintf(&b, "%d. %s\n", i+1, stripStepOrdinal(step))
		}
		b.WriteString("\n")
		switch r.Decision {
		case DecisionPending:
			b.WriteString("⏸ 该方案待审批确认后执行。\n\n")
		case DecisionApproved:
			b.WriteString("✅ 该方案已审批通过并进入执行。\n\n")
		case DecisionRejected:
			b.WriteString("❌ 该方案已驳回，需修订后重提。\n\n")
		}
	}

	if r.Risk != "" || r.Rollback != "" {
		b.WriteString("**风险与回退**：\n\n")
		if r.Risk != "" {
			fmt.Fprintf(&b, "- 风险：%s\n", r.Risk)
		}
		if r.Rollback != "" {
			fmt.Fprintf(&b, "- 回退：%s\n", r.Rollback)
		}
		b.WriteString("\n")
	}

	b.WriteString("**未决项与置信度**：\n\n")
	if len(r.NeedsFollowup) > 0 {
		fmt.Fprintf(&b, "- 待追加域：%s\n", strings.Join(r.NeedsFollowup, "、"))
	}
	fmt.Fprintf(&b, "- 置信度：%s\n", r.Confidence)
	if len(r.Verdicts) > 0 {
		b.WriteString("**合议裁决**：\n\n")
		for _, v := range r.Verdicts {
			fmt.Fprintf(&b, "- [%s] %s", v.Stance, v.Agent)
			if v.Reason != "" {
				fmt.Fprintf(&b, "（%s）", v.Reason)
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	if r.Summary != "" {
		fmt.Fprintf(&b, "- 小结：%s\n", r.Summary)
	}
	return b.String()
}
