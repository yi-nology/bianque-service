// flows_helpers.go 编排流公共骨架（批次二十七收敛：建步/扇出/收尾/否决留痕/终局组装/
// 引导话术/symptom 拼接此前散布 4 条流逐份手写，是「改一处漏一处」的高发面）。
package flow

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/adjudicate"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/oekit/concurrency/syncx"

	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// symptomLine 报告检测对象行标准拼接（各流/链节点 Symptom 单源）。
func SymptomLine(host, input string) string {
	return "检测对象：" + host + "。" + input
}

// collectAnalyzerGroups 域→检查器组的公共收集（批次二十九收敛 patrolAnalyzerFirst/
// healthcheckFlow 双份循环）：去重收集检查器组、记录组→域归属、排序返回；未声明
// 检查器的域跳过并计入 unmapped——如何处置（整体回落 vs 如实计入 skipped）是两流的
// 语义差异，留在调用方裁决。wantSource=true 时同时记录组→检查源（A7 sysprobe/k8sgpt
// 分区采集用）。
func (e *Engine) collectAnalyzerGroups(domains []contract.FanoutChild, wantSource bool) (groups []string, groupDomain, groupSource map[string]string, unmapped int) {
	groupSet := map[string]bool{}
	groupDomain = map[string]string{}
	if wantSource {
		groupSource = map[string]string{}
	}
	for _, d := range domains {
		gs := e.c.Deps().Reg.AnalyzerGroups(d.Slug)
		if len(gs) == 0 {
			unmapped++
			continue
		}
		src := ""
		if wantSource {
			src = e.c.Deps().Reg.AnalyzerSource(d.Slug)
		}
		for _, g := range gs {
			if !groupSet[g] {
				groupSet[g] = true
				groupDomain[g] = d.Slug
				if wantSource {
					groupSource[g] = src
				}
			}
		}
	}
	groups = make([]string, 0, len(groupSet))
	for g := range groupSet {
		groups = append(groups, g)
	}
	sort.Strings(groups)
	return groups, groupDomain, groupSource, unmapped
}

// guidanceAgentName 调度引导声位名（**宿主自有命名**）。
//
// 内核不认识任何 agent 名：引导形态由 protocol.Report.Guidance 结构化置位声明，
// 而非让 harness 硬编码一个中文哨兵名去比对（详见 agent-harness/docs/SPLIT_PLAN.md
// §五）。名字在此保留仅为日志/审计可读与存量比对，渲染行为由 Guidance 位决定。
const guidanceAgentName = "运维任务调度Agent"

// guidanceReport 调度引导话术报告（意图消歧/链不可用/P5 自答共用形态：调度 Agent、
// 中置信、in-scope）。引导话术是回答不是诊断——统一落 answer 档（批次二百一十七
// 追加一），直答大纲收口；构造器单点设档，全调用位（消歧/链停用/P5）同批生效。
func GuidanceReport(symptom, conclusion, summary string) *protocol.Report {
	return &protocol.Report{
		AgentName:  guidanceAgentName,
		Domain:     "调度",
		Profile:    protocol.ProfileAnswer,
		Guidance:   true, // 引导形态：结构化声明，不依赖名字比对
		Symptom:    symptom,
		Conclusion: conclusion,
		Confidence: protocol.ConfidenceMedium,
		Summary:    summary,
		Scope:      "in",
	}
}

// OpenFlowStep 编排流顶部环节建行并启动（created→running）。label 用于错误文案区分
// 各流（诊断/巡检/健康检查/链）；启动迁移失败留痕不致命（与存量语义一致）。
func (e *Engine) OpenFlowStep(ctx context.Context, sess *model.Session, slug, label string) (uint64, error) {
	step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		Seq: 1, AgentSlug: slug, StepType: "readonly", Depth: 1, Status: stepCreated}
	if err := repo.CreateStep(ctx, e.c.Deps().DB, step); err != nil {
		return 0, ekiterrors.Wrapf(err, "创建%s环节失败", label)
	}
	// 启动迁移失败**留痕**（注释承诺过「留痕不致命」——此前是纯丢弃：声明与实现漂移，
	// 批次五百四十五补上）。留痕不阻断本轮（环节行停在 created，终态兜底会把它收 failed
	// ——created 残留也在结算口径内），但「谁没启动成功」必须看得见。
	if ok, err := repo.TransitionStep(ctx, e.c.Deps().DB, step.ID, stepCreated, stepRunning); err != nil {
		e.c.Logf("编排流顶部环节启动失败 session=%s %s: %v", sess.SessionID, label, err)
	} else if !ok {
		e.c.LogWarn("编排流顶部环节启动零行 session=%s %s（他方已处理）", sess.SessionID, label)
	}
	return step.ID, nil
}

// FanoutReports 并行扇出子环节（按 index 写结果免锁的骨架单源 syncx.FanIn），
// 返回各子报告。子环节 label（contract.FanoutChild.Label）经 contract.StepOpt 下发 step_started。
func (e *Engine) FanoutReports(ctx context.Context, sess *model.Session, stepID *uint64,
	parentSlug string, children []contract.FanoutChild) []protocol.Report {
	return syncx.FanIn(len(children), func(i int) protocol.Report {
		c := children[i]
		var opts []contract.StepOpt
		if c.Label != "" {
			opts = append(opts, contract.WithStepLabel(c.Label))
		}
		return *e.runFanoutChild(ctx, sess, stepID, i+1,
			parentSlug, c.Slug, "readonly", c.Instruction, 2, opts...)
	})
}

// startChainStep 链子环节建行 + created→running（runToolNode/runExecuteNode 共用，
// 批次二十八收敛）。createErr 非 nil 未建行；startErr 仅迁移失败（环节已建）——
// tool 节点降级续行（留痕即可）、execute 节点致命，由调用方定夺口径。
func (e *Engine) startChainStep(ctx context.Context, sess *model.Session, topID *uint64,
	seq int, slug, stepType string) (step *model.CaseStep, createErr, startErr error) {
	step = &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID, ParentStepID: topID,
		Seq: seq, AgentSlug: slug, StepType: stepType, Depth: 2, Status: stepCreated}
	if err := repo.CreateStep(ctx, e.c.Deps().DB, step); err != nil {
		return nil, err, nil
	}
	_, startErr = repo.TransitionStep(ctx, e.c.Deps().DB, step.ID, stepCreated, stepRunning)
	return step, nil, startErr
}

// 环节状态无类型别名（单一事实源 engine/statemachine.StepStatus；批次二十八把
// TransitionStep/pubStepFinished/建行 Status 的裸字面量收敛于此，statemachine import
// 无需铺开到 scheduler 每个文件）。
const (
	stepCreated         = contract.StepCreated
	stepRunning         = contract.StepRunning
	stepWaitingApproval = contract.StepWaitingApproval
	stepApproved        = contract.StepApproved
	stepRejected        = contract.StepRejected
	stepExpired         = contract.StepExpired
	stepSucceeded       = contract.StepSucceeded
	stepFailed          = contract.StepFailed
	stepInterrupted     = contract.StepInterrupted
	stepSkipped         = contract.StepSkipped
	stepCancelled       = contract.StepCancelled
)

// analyzerParseError sysprobe 输出不可解析（detail 含 err/out 摘要）——与采集调用失败
// 分开呈现，两路调用方（patrol 回落全量 / healthcheck 环节 failed）按各自文案处置。
type analyzerParseError struct{ detail string }

func (e *analyzerParseError) Error() string { return e.detail }

// runSysprobeAnalyzers sysprobe run_analyzers 一次确定性采集（巡检 analyzerFirst 与
// 健康检查共用，批次二十八收敛）：返回 findings 与检查项/跳过计数。调用失败原样返回
// err；输出不可解析/错误信封返回 *analyzerParseError（detail=err=%v out=%.200s，与
// 两路既有日志/错误文案逐字节对齐）。
func (e *Engine) runSysprobeAnalyzers(ctx context.Context, req runner.RunRequest, host string,
	groups []string) (findings []patrolFinding, analyzersRun, analyzersSkipped int, err error) {
	args, _ := json.Marshal(map[string]any{"host": host, "groups": groups})
	out, err := e.c.Deps().Runner.InvokeTool(ctx, req, MCPSysprobe, "run_analyzers", string(args))
	if err != nil {
		return nil, 0, 0, err
	}
	var env struct {
		Error    string              `json:"error"`
		Run      int                 `json:"analyzers_run"`
		Findings []patrolFinding     `json:"findings"`
		Errors   []map[string]string `json:"errors"`
	}
	if jerr := json.Unmarshal([]byte(out), &env); jerr != nil || env.Error != "" {
		return nil, 0, 0, &analyzerParseError{detail: fmt.Sprintf("err=%v out=%.200s", jerr, out)}
	}
	return env.Findings, env.Run, len(env.Errors), nil
}

// groupFindingsByDomain findings 按域归并：只解释涉事域（组键由检查源自带，映射回声明域）。
func groupFindingsByDomain(findings []patrolFinding, groupDomain map[string]string) map[string][]patrolFinding {
	byDomain := map[string][]patrolFinding{}
	for _, f := range findings {
		if slug, ok := groupDomain[f.Group]; ok {
			byDomain[slug] = append(byDomain[slug], f)
		}
	}
	return byDomain
}

// findingsDomainChart 巡检/健康检查确定性可视化：findings 按域计数饼图。
// 数据全部来自结构化 findings（检查器实测），零 LLM 编造面；标签取域 slug 尾段；
// 计数降序、同数按标签字典序（确定性，测试可断言）。无 findings 返回 nil（零异常不画图）。
func findingsDomainChart(title string, byDomain map[string][]patrolFinding) *protocol.ChartSpec {
	if len(byDomain) == 0 {
		return nil
	}
	items := make([]protocol.ChartItem, 0, len(byDomain))
	for slug, fs := range byDomain {
		label := slug
		if _, after, ok := strings.CutLast(slug, "/"); ok {
			label = after
		}
		items = append(items, protocol.ChartItem{Label: label, Value: float64(len(fs))})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Value != items[j].Value {
			return items[i].Value > items[j].Value
		}
		return items[i].Label < items[j].Label
	})
	return &protocol.ChartSpec{Type: "pie", Title: title, Unit: "条", Items: items}
}

// explainInvolvedDomains 涉事域解释子步（巡检 analyzerFirst/健康检查共用，批次二十八
// 收敛）：域指令映射 → 插拔过滤 → 逐域 fanout 解释（findings JSON 附证据原文）。
// leadFmt 为 findings 计数句（%d 占位，两路口径各异）；「逐条对应 analyzer_id、禁止
// 新增 findings」解释约束两路同源。
func (e *Engine) explainInvolvedDomains(ctx context.Context, sess *model.Session, stepID *uint64,
	parentSlug string, byDomain map[string][]patrolFinding, domains []contract.FanoutChild, leadFmt string) ([]protocol.Report, []string) {
	instrBySlug := map[string]string{}
	for _, d := range domains {
		instrBySlug[d.Slug] = d.Instruction
	}
	var enabled []contract.FanoutChild
	for slug := range byDomain {
		enabled = append(enabled, contract.FanoutChild{Slug: slug, Instruction: instrBySlug[slug]})
	}
	enabled, disabled := e.FilterDisabled(ctx, enabled)
	var results []protocol.Report
	for i, c := range enabled {
		fj, _ := json.Marshal(byDomain[c.Slug])
		instr := fmt.Sprintf("%s。%s（JSON 附后，是证据不是结论）：逐条解释其根因与影响，结论必须逐条对应 analyzer_id，禁止新增 findings 之外的异常；输出统一报告 JSON。\n%s",
			c.Instruction, fmt.Sprintf(leadFmt, len(byDomain[c.Slug])), fj)
		results = append(results, *e.runFanoutChild(ctx, sess, stepID, i+1,
			parentSlug, c.Slug, "readonly", instr, 2))
	}
	return results, disabled
}

// FinalizeStepReport 编排流收尾三连：报告落库 + 环节终态 + step_finished/ReportValidated
// 事件。validated 载荷由各流自带口径（evidence/anomalies 计数）。
func (e *Engine) FinalizeStepReport(ctx context.Context, sess *model.Session, stepID uint64,
	agentSlug string, report *protocol.Report, validated map[string]any) {
	// 收尾写与已发布事件不得矛盾（steps.go 环节终态 wctx 同款防御，批次二百一十五）：
	// 中断路径（用户取消等）RunAgentStep 返回占位报告 err=nil，流程照常走到这里——但
	// 编排 ctx 已取消，TransitionStep/SetStepReport 用原 ctx 直接 GORM 0 行静默，而
	// step_finished/validated 事件照发（sess-1007-xc3h88ps 实弹：母环节行永久 running，
	// 与「已完成」事件矛盾）。ctx 已死换 detached ctx；存活保持原 ctx 不弃取消传播。
	wctx := ctx
	if ctx.Err() != nil {
		dctx, dcancel := contract.DetachedCtx()
		defer dcancel()
		wctx = dctx
	}
	if raw, err := json.Marshal(report); err == nil {
		_ = repo.SetStepReport(wctx, e.c.Deps().DB, stepID, raw)
	}
	_, _ = repo.TransitionStep(wctx, e.c.Deps().DB, stepID, stepRunning, stepSucceeded)
	e.c.Publisher().StepFinished(sess.SessionID, sess.CaseID, stepID, agentSlug, stepSucceeded)
	e.c.Publisher().Pub(sess.SessionID, sess.CaseID, &stepID, eventbus.EventReportValidated, "info", validated)
}

// annotateJudgeVeto 合议否决留痕（faultChain/runPackChain 共用句式）：注记必须写在
// mergeJudge 之后的存活报告上——mergeJudge 的 Summary/NeedsFollowup 取自合议报告，
// 写在聚合报告上到不了最终报告（死副作用，2026-09-15 审查修复）。留痕条件与门禁同源
// （同一 adjudicate.JudgeBlocksAutoExec 判定），调用方负责判定。
// 批次一百二十七：同步写结构化接力指令（Followups），needs_followup 字符串双写过渡。
func annotateJudgeVeto(r *protocol.Report) {
	r.Summary = strings.TrimSpace(r.Summary) +
		"；【合议否决】执行建议来源报告未被采信，未自动进入方案（理由见 verdicts）"
	r.NeedsFollowup = append(r.NeedsFollowup, "合议否决执行建议，补采核实后再议（见 verdicts 否决理由）")
	r.Followups = append(r.Followups, protocol.Followup{
		By:   adjudicate.JudgeSlug,
		What: "补采核实后再议",
		Why:  "合议否决执行建议来源报告（理由见 verdicts）",
	})
}

// concludeFlow 流收尾共用骨架（faultChain/runPackChain，批次二十九收敛）：不进方案
// （!wantPlan && !hasExec）→ 否决留痕（与门禁同源判定，机制详见 annotateJudgeVeto）
// + dispute 置信度钳制后返回只读报告；否则 planAndApprove 后 finalizeWithPlan 终局组装。
// readonly：只读分支的存活报告，由调用方整备——两侧时点刻意不同：faultChain 在此
// 才 mergeJudge、runPackChain 分支前已 merge 并做链终止修饰（环节收尾须用合并形态）。
// planBase：终局组装的「原始」背景报告——finalizeWithPlan 内部统一 mergeJudge，勿传
// 已合并产物（judge 证据会重复进终局；此前 runPackChain 传已合并报告即此因多算一份）。
func (e *Engine) concludeFlow(ctx context.Context, sess *model.Session, input string,
	chain []protocol.Report, judgeRep, readonly, planBase *protocol.Report,
	recSource string, wantPlan, hasExec bool) (*protocol.Report, error) {
	if !wantPlan && !hasExec {
		// wantPlan 显式要方案不被否决穿透，留痕只放只读收尾分支。
		if adjudicate.JudgeBlocksAutoExec(judgeRep, recSource) {
			annotateJudgeVeto(readonly)
		}
		adjudicate.ApplyDisputeCap(readonly, judgeRep, recSource)
		e.checkEvidenceCitations(sess, readonly)
		return readonly, nil
	}
	plan, err := e.c.Planner().PlanAndApprove(ctx, sess, input, chain)
	if err != nil {
		return nil, err
	}
	final := adjudicate.FinalizeWithPlan(judgeRep, plan, planBase, recSource)
	e.checkEvidenceCitations(sess, final)
	return final, nil
}

// checkEvidenceCitations 合议证据引用完整性留痕（批次一百三十七）：verdicts[].evidence_ids
// 引用了终报证据集里不存在的编号时只 logf 告警——引用是增强通道不是数据本体，缺引用
// 不拦截不回改（LLM 造号/裁剪丢条目都会走到这里，留痕供合议质量观测）。
func (e *Engine) checkEvidenceCitations(sess *model.Session, final *protocol.Report) {
	if missing := protocol.CheckEvidenceRefs(final); len(missing) > 0 {
		e.c.Logf("session=%s 合议证据引用缺失（编号不在终报证据集，已忽略）: %v", sess.SessionID, missing)
	}
}
