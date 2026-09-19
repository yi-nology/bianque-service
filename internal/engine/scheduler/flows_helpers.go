// flows_helpers.go 编排流公共骨架（批次二十七收敛：建步/扇出/收尾/否决留痕/终局组装/
// 引导话术/symptom 拼接此前散布 4 条流逐份手写，是「改一处漏一处」的高发面）。
package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// symptomLine 报告检测对象行标准拼接（各流/链节点 Symptom 单源）。
func symptomLine(host, input string) string {
	return "检测对象：" + host + "。" + input
}

// guidanceReport 调度引导话术报告（意图消歧/链不可用/P5 自答共用形态：调度 Agent、
// 中置信、in-scope）。
func guidanceReport(symptom, conclusion, summary string) *protocol.Report {
	return &protocol.Report{
		AgentName:  "运维任务调度Agent",
		Domain:     "调度",
		Symptom:    symptom,
		Conclusion: conclusion,
		Confidence: protocol.ConfidenceMedium,
		Summary:    summary,
		Scope:      "in",
	}
}

// openFlowStep 编排流顶部环节建行并启动（created→running）。label 用于错误文案区分
// 各流（诊断/巡检/健康检查/链）；启动迁移失败留痕不致命（与存量语义一致）。
func (s *Scheduler) openFlowStep(ctx context.Context, sess *model.Session, slug, label string) (uint64, error) {
	step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		Seq: 1, AgentSlug: slug, StepType: "readonly", Depth: 1, Status: "created"}
	if err := repo.CreateStep(ctx, s.d().DB, step); err != nil {
		return 0, fmt.Errorf("创建%s环节失败: %w", label, err)
	}
	_, _ = repo.TransitionStep(ctx, s.d().DB, step.ID, "created", "running")
	return step.ID, nil
}

// fanoutReports 并行扇出子环节（按 index 写结果免锁），返回各子报告。
func (s *Scheduler) fanoutReports(ctx context.Context, sess *model.Session, stepID *uint64,
	parentSlug string, children []fanoutChild) []protocol.Report {
	results := make([]protocol.Report, len(children))
	var wg sync.WaitGroup
	for i, c := range children {
		wg.Add(1)
		go func(i int, c fanoutChild) {
			defer wg.Done()
			results[i] = *s.runFanoutChild(ctx, sess, stepID, i+1,
				parentSlug, c.slug, "readonly", c.instruction, 2)
		}(i, c)
	}
	wg.Wait()
	return results
}

// finalizeStepReport 编排流收尾三连：报告落库 + 环节终态 + step_finished/ReportValidated
// 事件。validated 载荷由各流自带口径（evidence/anomalies 计数）。
func (s *Scheduler) finalizeStepReport(ctx context.Context, sess *model.Session, stepID uint64,
	agentSlug string, report *protocol.Report, validated map[string]any) {
	if raw, err := json.Marshal(report); err == nil {
		_ = repo.SetStepReport(ctx, s.d().DB, stepID, raw)
	}
	_, _ = repo.TransitionStep(ctx, s.d().DB, stepID, "running", "succeeded")
	s.pubStepFinished(sess.SessionID, sess.CaseID, stepID, agentSlug, "succeeded")
	s.pub(sess.SessionID, sess.CaseID, &stepID, eventbus.EventReportValidated, "info", validated)
}

// annotateJudgeVeto 合议否决留痕（faultChain/runPackChain 共用句式）：注记必须写在
// mergeJudge 之后的存活报告上——mergeJudge 的 Summary/NeedsFollowup 取自合议报告，
// 写在聚合报告上到不了最终报告（死副作用，2026-09-15 审查修复）。留痕条件与门禁同源
// （同一 judgeBlocksAutoExec 判定），调用方负责判定。
func annotateJudgeVeto(r *protocol.Report) {
	r.Summary = strings.TrimSpace(r.Summary) +
		"；【合议否决】执行建议来源报告未被采信，未自动进入方案（理由见 verdicts）"
	r.NeedsFollowup = append(r.NeedsFollowup, "合议否决执行建议，补采核实后再议（见 verdicts 否决理由）")
}

// finalizeWithPlan 终局组装（faultChain/runPackChain 共用）：合议报告为体（裁决/校准
// 置信度进终报），建议经 mergeJudge 只从 plan 透传；base（聚合报告）的证据/足迹前序
// 合并——judge=nil fail-open/门关时 mergeJudge 只拷 plan，丢 base 段即行为回归
// （2026-09-15 终审修复），末了套 dispute 置信度钳制。
func finalizeWithPlan(judgeRep, plan, base *protocol.Report, recSource string) *protocol.Report {
	final := mergeJudge(judgeRep, plan)
	final.Evidence = append(append([]protocol.Evidence{}, base.Evidence...), final.Evidence...)
	final.ExecutedSteps = append(append(protocol.StringList{}, base.ExecutedSteps...), final.ExecutedSteps...)
	applyDisputeCap(final, judgeRep, recSource)
	return final
}
