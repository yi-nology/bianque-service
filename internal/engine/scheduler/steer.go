package scheduler

// 接管（运行中 takeover 注入）的收尾语义：环节摘要报告构建。
// spec 2026-09-13-interrupt-insert §5——机械拼接不调 LLM：收尾在 detached ctx 里跑，
// 须快且不引入新失败面；摘要经下一轮 dialogueHistory 的「上一轮系统结论」槽自动进 prompt。

import (
	"context"
	"encoding/json"
	"strings"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/agentkit/textutil"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/engine/statemachine"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// 摘要体量上限：单环节 summary 截 150 字、全文截 1200 字（dialogueHistory 的上一轮结论
// 槽截 1600 字，为标题与尾注留余量）。
const (
	steerStepSummaryCap = 150
	steerReportCap      = 1200
)

// steeredReport 被接管轮的收尾报告：已完成环节（StatusSucceeded）产出摘要。
// 只计成功环节——skipped/rolled_back/rejected 无有效产出，失败环节留给下一轮重新评估。
func steeredReport(ctx context.Context, db *gorm.DB, sessionID string) string {
	steps, err := repo.ListStepsBySession(ctx, db, sessionID)
	if err != nil {
		return "## 已按新指令接管\n\n当前编排被用户的新输入中断（环节明细读取失败）。"
	}
	var b strings.Builder
	b.WriteString("## 已按新指令接管\n\n当前编排被用户的新输入中断，已完成环节：\n")
	n := 0
	for _, st := range steps {
		if st.Status != string(statemachine.StatusSucceeded) {
			continue
		}
		var rep protocol.Report
		_ = json.Unmarshal(st.ReportJSON, &rep) // 畸形报告按空 summary 处理，不因单环节阻断收尾
		b.WriteString("\n- ")
		b.WriteString(st.AgentSlug)
		b.WriteString("：")
		b.WriteString(textutil.TruncEllipsis(strings.TrimSpace(rep.Summary), steerStepSummaryCap))
		n++
	}
	if n == 0 {
		b.WriteString("（尚未完成任何环节）")
	}
	b.WriteString("\n\n未完成部分将结合新指令重新评估。")
	return textutil.TruncEllipsis(b.String(), steerReportCap)
}
