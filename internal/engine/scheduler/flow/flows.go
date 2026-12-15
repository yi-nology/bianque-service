package flow

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/adjudicate"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	rpt "git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/report"
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// 编排流：单 agent 直派 / 故障链 / 巡检 / 包声明诊断链。

// simpleAgentFlow 单 agent 直派（ask-ops / security-assistant，P0/P4）。
func (e *Engine) SimpleAgentFlow(ctx context.Context, sess *model.Session, slug, input string) (*protocol.Report, error) {
	step, report, err := e.RunAgentStep(ctx, sess, nil, 1, "ops-scheduler", slug, "readonly", input, 1, nil)
	if err != nil {
		return nil, err
	}
	// 合议泛化（专家调度设计 2026-09-24 阶段二）：直派低置信且 conf verdict_judge.
	// judge_flows 显式启用 "direct" 时，同域二次意见 + judge 校准——多源分裂才触发
	// （adjudicate.JudgeReason 触发门不变），门关/无兄弟/二次失败一律 fail-open 按原报告收口。
	if e.c.Adjudicator().JudgeEnabled("direct") && report != nil && report.Confidence == protocol.ConfidenceLow {
		if sib := e.siblingInDomain(ctx, slug); sib != "" {
			_, rep2, err2 := e.RunAgentStep(ctx, sess, nil, 2, "ops-scheduler", sib, "readonly", input, 1, nil)
			if err2 == nil && rep2 != nil {
				if merged := e.c.Adjudicator().RunVerdictJudge(ctx, sess, &step.ID, 3, "ops-scheduler", "direct",
					input, "second_opinion", []protocol.Report{*report, *rep2}); merged != nil {
					report = merged
				}
			}
		}
	}
	return report, nil
}

// faultChain 故障诊断链（确定性编排）：并行专业诊断 → N→1 聚合 → 方案 → 审批 → 执行 → 验证。
func (e *Engine) FaultChain(ctx context.Context, sess *model.Session, input string, wantPlan bool) (*protocol.Report, error) {
	// ① 诊断环节（readonly；workflow/fault-diagnosis 作为聚合者）。
	diagID, err := e.OpenFlowStep(ctx, sess, agents.HardRuleTarget, "诊断")
	if err != nil {
		return nil, err
	}
	e.c.Publisher().Pub(sess.SessionID, sess.CaseID, &diagID, eventbus.EventStepStarted, "info", map[string]any{"agent": agents.HardRuleTarget})

	// 【专项诊断】前缀是 mock 分派嗅探标记（llm/mock.go），不得改动字面。
	children, _ := e.FilterDisabled(ctx, []contract.FanoutChild{
		{Slug: "specialists/memory-analysis", Instruction: "【专项诊断】内存维度专项检查：" + input},
		{Slug: "specialists/io-analysis", Instruction: "【专项诊断】IO 与存储维度专项检查：" + input},
		{Slug: "specialists/network-analysis", Instruction: "【专项诊断】网络维度专项检查：" + input},
		{Slug: agents.AskOpsSlug, Instruction: "【专项诊断】采集与问题相关的性能快照、日志与进程事实：" + input},
	})
	results := e.FanoutReports(ctx, sess, &diagID, agents.HardRuleTarget, children)

	diagReport, diagRecSource := rpt.Aggregate(agents.HardRuleTarget, results)
	diagReport.Symptom = SymptomLine(sess.Host, input)
	e.FinalizeStepReport(ctx, sess, diagID, agents.HardRuleTarget, &diagReport,
		map[string]any{"confidence": diagReport.Confidence, "evidence": len(diagReport.Evidence)})

	// ② 日志时间线环节（故障链标配：时间线证据是根因/方案的公共输入）。
	chain := []protocol.Report{diagReport}
	if _, rep, err := e.RunAgentStep(ctx, sess, &diagID, 5, agents.HardRuleTarget,
		"workflow/log-analysis", "readonly", "重建本案例相关事件时间线，提取错误级日志关键证据", 2, []protocol.Report{diagReport}); err == nil && rep != nil {
		chain = append(chain, *rep)
	}
	// ③ 根因环节（wantPlan 或已有可执行建议时执行：假设→证伪→定论）。
	hasExec := diagReport.Recommendation != nil && diagReport.Recommendation.Action != protocol.ActionNone
	if wantPlan || hasExec {
		if _, rep, err := e.RunAgentStep(ctx, sess, &diagID, 6, agents.HardRuleTarget,
			"workflow/rootcause-analysis", "readonly", "基于诊断聚合与事件时间线定论根因（假设→证伪→定论）", 2, chain); err == nil && rep != nil {
			chain = append(chain, *rep)
		}
	}

	// ③' 结论合议（spec 2026-09-15-verdict-judge-design §5）：输入=各专家原始报告
	//（非聚合报告——逐份独立置信度与结论正是合议对象）+ 时间线 + 根因；门不过/失败
	// 返回 nil=现状逐字节。recSource 随事件留痕（spec §8 契约），并作 reject/dispute 判据。
	judgeInput := append(append([]protocol.Report{}, results...), chain[1:]...)
	judgeRep := e.c.Adjudicator().RunVerdictJudge(ctx, sess, &diagID, 7, agents.HardRuleTarget, adjudicate.FlowFaultChain,
		input, diagRecSource, judgeInput)
	if judgeRep != nil {
		chain = append(chain, *judgeRep) // 合议报告进 chain artifacts：wantPlan 显式要方案时方案环节可见裁决
	}

	// ④ 方案环节判据 = 用户意图（wantPlan）或诊断给出可执行建议；合议 reject 了建议
	// 来源报告时阻塞自动进方案（唯一「牙齿」），dispute 仅钳置信度。
	// （diagReport 自 ③ 起未再变化，hasExec 判据沿用。）
	if hasExec && adjudicate.JudgeBlocksAutoExec(judgeRep, diagRecSource) {
		hasExec = false
	}
	// 裁决选边（批次一百二十八）：dispute 场景把被采信报告的执行建议换入聚合（reject
	// 保持阻塞不选边，牙齿不被中和），recSource 随选边更新——下游 dispute 钳制随新
	// 来源（verdict_judged 事件先于选边发布，provenance 以终报 summary/followups 为准，
	// 批次一百三十一勘误）；必须在阻塞判定之后、mergeJudge 之前（orig 携带被采信建议）。
	diagRecSource = adjudicate.ApplyJudgeEndorsement(&diagReport, judgeRep, judgeInput, diagRecSource)
	// ④' 收尾（concludeFlow 共用骨架）：只读分支在此 mergeJudge（diagReport 自 ③ 起
	// 未再变化，hasExec 判据沿用）；方案分支 base 传原始聚合报告。
	return e.concludeFlow(ctx, sess, input, chain, judgeRep,
		adjudicate.MergeJudge(judgeRep, &diagReport), &diagReport, diagRecSource, wantPlan, hasExec)
}

// MCPSysprobe 确定性巡检分析器 server 名（mcp.servers 键 = bianque-tools catalog 注册名）。
const MCPSysprobe = "sysprobe"

// patrolDomains 巡检扇出域清单（patrolFlow / healthcheckFlow 共用；裁剪词表在 agents.yaml）。
// 【专项诊断】前缀是 mock 分派嗅探标记（llm/mock.go）——巡检两条路径与健康检查的解释
// 子步指令同源于此，一处加标记三处生效（合议低置信夹具依赖），不得改动字面。
// patrolDomains 巡检域清单：平台 4 域固定；装了 k8s-pack（Registry 声明 k8sgpt 检查源，
// A7 检查源适配器）且 k8sgpt server 真实装配（pool 在列、未被运行时禁用）时追加 K8s
// 集群域——双门缺一不接：只看包声明会让无 k8sgpt 的环境多出一个必然失败的巡检域
// （实弹 2026-09-19：oo/k8s 树合并后 e2e 巡检域数 4→5 即此因）。
func (e *Engine) patrolDomains() []contract.FanoutChild {
	domains := e.basePatrolDomains()
	if e.c.Deps().Reg != nil && e.c.Deps().Reg.AnalyzerSource("specialists/k8s-health") == "k8sgpt" && e.k8sgptWired() {
		domains = append(domains,
			contract.FanoutChild{Slug: "specialists/k8s-health", Instruction: "【专项诊断】K8s 集群维度巡检：workload/节点/配置异常"})
	}
	return domains
}

// k8sgptWired k8sgpt server 是否真实装配：pool 在列（conf enabled）且未被页面运行时禁用。
func (e *Engine) k8sgptWired() bool {
	if e.c.Deps().Pool == nil || e.c.Deps().MCPDisabled["k8sgpt"] {
		return false
	}
	return slices.Contains(e.c.Deps().Pool.Servers(), "k8sgpt")
}

// basePatrolDomains 平台基座 4 域（sysprobe 检查源；healthcheck/patrol 共用基座）。
func (e *Engine) basePatrolDomains() []contract.FanoutChild {
	return []contract.FanoutChild{
		{Slug: "specialists/security-assistant", Instruction: "【专项诊断】安全基线巡检：security-switch/SELinux/审计/认证/SSH 配置"},
		{Slug: "specialists/memory-analysis", Instruction: "【专项诊断】内存维度巡检"},
		{Slug: "specialists/io-analysis", Instruction: "【专项诊断】IO 与存储维度巡检"},
		{Slug: "specialists/network-analysis", Instruction: "【专项诊断】网络维度巡检"},
	}
}

// patrolFlow 巡检编排（P1 第二入口）：并行多域只读采集 → 异常项聚合。
// A1 analyzerFirst（spec 2026-09-14-aiops-uplift-design §1）：裁剪后所有域都声明了
// 检查器组时先跑 sysprobe 采集结构化 findings——全空直出「无异常」（零 LLM）；有异常
// 仅对涉事域 fanout 解释子步（findings 是证据不是结论，解释禁止新增）。未声明映射 /
// sysprobe 不可达 → 回落存量全量路径（逐字节现状，存量包零破坏）。
func (e *Engine) PatrolFlow(ctx context.Context, sess *model.Session, input string) (*protocol.Report, error) {
	patrolID, err := e.OpenFlowStep(ctx, sess, "workflow/system-patrol", "巡检")
	if err != nil {
		return nil, err
	}

	domains := e.patrolDomains()
	// 巡检域裁剪：单域问题不值得全身体检（实弹复盘 2026-09-09：LLM 把"负载曲线"判进
	// 巡检入口，5 域全量 248k tok 换一份相关报告）。词表 = agents.yaml symptoms，无硬编码。
	trimmed := trimPatrolDomains(e.c.Deps().Reg.Routing(), input, domains)
	if e.c.Deps().AnalyzerFirst {
		if rep, ok := e.patrolAnalyzerFirst(ctx, sess, &patrolID, trimmed, input); ok {
			return rep, nil
		}
	}
	children := append([]contract.FanoutChild{{Slug: agents.AskOpsSlug, Instruction: "巡检采集：性能快照、系统清单、日志设施状态。巡检诉求：" + input}},
		trimmed...)
	children, patrolSkipped := e.FilterDisabled(ctx, children)
	// 裁剪留痕：实际要跑的子域清单随 step_started 落台账——审计时看得出巡检为何只有 N 个子环节。
	domainsRun := make([]string, len(children))
	for i, c := range children {
		domainsRun[i] = c.Slug
	}
	e.c.Publisher().Pub(sess.SessionID, sess.CaseID, &patrolID, eventbus.EventStepStarted, "info",
		map[string]any{"agent": "workflow/system-patrol", "domains": domainsRun})
	results := e.FanoutReports(ctx, sess, &patrolID, "workflow/system-patrol", children)

	report, _ := rpt.Aggregate("workflow/system-patrol", results)
	// ③' 结论合议（spec 2026-09-15-verdict-judge-design §5）：巡检无执行建议链路，
	// recSource 不留痕（reject 无门禁效果，只落裁决+置信度）；mergeJudge 后走既有收尾。
	judgeRep := e.c.Adjudicator().RunVerdictJudge(ctx, sess, &patrolID, len(children)+1, "workflow/system-patrol", "patrol",
		input, "", results)
	report = *adjudicate.MergeJudge(judgeRep, &report)
	report.Symptom = SymptomLine(sess.Host, input)
	report.Domain = "巡检"
	if len(patrolSkipped) > 0 {
		report.Summary += "（已停用跳过：" + strings.Join(patrolSkipped, "、") + "）"
	}
	e.finalizePatrolStep(ctx, sess, &patrolID, &report)
	return &report, nil
}

// patrolAnalyzerFirst A1 确定性巡检路径：一次 run_analyzers 采集 → 零 findings 直出无异常
// （零 LLM）；有 findings 仅对涉事域 fanout 解释子步。返回 ok=false 表示回落存量全量路径
// （域未全声明映射 / sysprobe 不可达 / 输出不可解析——回落是特性不是错误，留痕即可）。
func (e *Engine) patrolAnalyzerFirst(ctx context.Context, sess *model.Session, patrolID *uint64,
	domains []contract.FanoutChild, input string) (*protocol.Report, bool) {
	// 按检查源分区（A7 检查源适配器，决策点 5）：sysprobe 域共用一次 run_analyzers；
	// k8sgpt 域走 analyze（经 mapK8sgptFindings 映射统一 Finding 信封）。任一源失败
	// → 整体回落全量路径（回落是特性不是错误，留痕即可）。
	groups, groupDomain, groupSource, unmapped := e.collectAnalyzerGroups(domains, true)
	if unmapped > 0 {
		return nil, false // 有域未声明检查器 → 部分映射会造成检查盲区，整体回落
	}
	if len(groups) == 0 {
		return nil, false
	}
	req := detPipeReq(sess, "workflow/system-patrol", *patrolID, "确定性巡检采集（分析器面）")

	findings := []patrolFinding{}
	analyzersRun, analyzersSkipped := 0, 0
	sysprobeGroups := make([]string, 0, len(groups))
	k8sgptGroups := make([]string, 0, len(groups))
	for _, g := range groups {
		if groupSource[g] == "k8sgpt" {
			k8sgptGroups = append(k8sgptGroups, g)
		} else {
			sysprobeGroups = append(sysprobeGroups, g)
		}
	}
	// step_started（mode=analyzer_first）在**两源采集全部成功后**发布：任一源失败即整体
	// 回落全量路径（回落自会发存量 step_started）——提前发布会让同一环节在事件流里出现
	// 两个互相矛盾的环节头（实弹审计发现）。
	if len(sysprobeGroups) > 0 {
		fs, run, skipped, err := e.runSysprobeAnalyzers(ctx, req, sess.Host, sysprobeGroups)
		if err != nil {
			if pe, ok := err.(*analyzerParseError); ok {
				e.c.Logf("session=%s 巡检分析器输出不可解析，回落全量路径: %s", sess.SessionID, pe.detail)
			} else {
				e.c.Logf("session=%s 巡检分析器面不可用，回落全量路径: %v", sess.SessionID, err)
			}
			return nil, false
		}
		analyzersRun = run
		analyzersSkipped = skipped
		findings = append(findings, fs...)
	}
	if len(k8sgptGroups) > 0 {
		out, err := e.c.Deps().Runner.InvokeTool(ctx, req, MCPK8sgpt, "analyze", `{"explain":false}`)
		if err != nil {
			e.c.Logf("session=%s k8sgpt 检查源不可用，回落全量路径: %v", sess.SessionID, err)
			return nil, false
		}
		fs, ok := mapK8sgptFindings(out, k8sgptGroups) // 池已开 TextResult（批次五百一十九）
		if !ok {
			e.c.Logf("session=%s k8sgpt 输出不可解析，回落全量路径: out=%.200s", sess.SessionID, out)
			return nil, false
		}
		findings = append(findings, fs...)
		analyzersRun += len(k8sgptGroups) // k8sgpt 一次 analyze 扫全组，按组计数对齐「检查 N 项」口径
	}
	// 采集成功：此刻才落 analyzer_first 环节头（裁剪域清单/检查器组随台账可审计）。
	modeDomains := make([]string, 0, len(domains))
	for _, d := range domains {
		modeDomains = append(modeDomains, d.Slug)
	}
	e.c.Publisher().Pub(sess.SessionID, sess.CaseID, patrolID, eventbus.EventStepStarted, "info",
		map[string]any{"agent": "workflow/system-patrol", "domains": modeDomains,
			"mode": "analyzer_first", "groups": groups})

	// findings 按域归并：只解释涉事域（组键由检查源自带，映射回声明域）。
	byDomain := groupFindingsByDomain(findings, groupDomain)

	var results []protocol.Report
	summaryNote := fmt.Sprintf("（analyzer_first：确定性检查 %d 项", analyzersRun)
	if analyzersSkipped > 0 {
		summaryNote += fmt.Sprintf("，跳过 %d 项", analyzersSkipped)
	}
	if len(byDomain) == 0 {
		summaryNote += "，零 LLM）"
		rep := &protocol.Report{
			AgentName:  "workflow/system-patrol",
			Domain:     "巡检",
			Symptom:    SymptomLine(sess.Host, input),
			Conclusion: fmt.Sprintf("确定性检查器 %d 项全部通过，未发现异常", analyzersRun-analyzersSkipped),
			Confidence: protocol.ConfidenceHigh,
			Summary:    "巡检完成：检查器面零异常" + summaryNote,
			Scope:      "in",
		}
		e.finalizePatrolStep(ctx, sess, patrolID, rep)
		return rep, true
	}
	summaryNote += fmt.Sprintf("，%d 条 findings 涉 %d 域）", len(findings), len(byDomain))

	results, disabled := e.explainInvolvedDomains(ctx, sess, patrolID, "workflow/system-patrol",
		byDomain, domains, "确定性检查器已采集到 %d 条结构化 findings")
	report, _ := rpt.Aggregate("workflow/system-patrol", results)
	// 结论合议（spec §5 patrol 流）：仅解释聚合后（零 findings 直出分支在上面已 return，
	// 保持零 LLM 卖点）；recSource 同全量路径不留痕。len(results)=过滤后解释子步数。
	judgeRep := e.c.Adjudicator().RunVerdictJudge(ctx, sess, patrolID, len(results)+1, "workflow/system-patrol", "patrol",
		input, "", results)
	report = *adjudicate.MergeJudge(judgeRep, &report)
	report.Symptom = SymptomLine(sess.Host, input)
	report.Domain = "巡检"
	report.Summary += summaryNote
	// 确定性可视化：findings 按域分布饼图（数据来自检查器实测，零编造面）。
	if c := findingsDomainChart("巡检异常项分布", byDomain); c != nil {
		report.Charts = rpt.MergeCharts(report.Charts, []protocol.ChartSpec{*c})
	}
	if len(disabled) > 0 {
		report.Summary += "（涉事域已停用跳过：" + strings.Join(disabled, "、") + "）"
	}
	e.finalizePatrolStep(ctx, sess, patrolID, &report)
	return &report, true
}

// finalizePatrolStep 巡检终态收尾（巡检/健康检查共用）：报告落库 + 环节终态 + 事件发布
// （FinalizeStepReport 骨架 + 巡检族 anomalies 口径）。
func (e *Engine) finalizePatrolStep(ctx context.Context, sess *model.Session, patrolID *uint64, report *protocol.Report) {
	e.FinalizeStepReport(ctx, sess, *patrolID, "workflow/system-patrol", report,
		map[string]any{"confidence": report.Confidence, "anomalies": len(report.Evidence)})
}

// healthcheckFlow A6 发布后健康验证入口（entry=healthcheck，spec
// 2026-09-14-aiops-uplift-design §6，HolmesGPT Operator 模式对应物）：全组检查器采集
// （仅已声明 analyzers.yaml 的域）→ 零 findings 静默 succeeded（无事不扰，降噪核心）；
// 有 findings 涉事域解释子步。不经意图路由、无 LLM 回落路径——配置不全是配置问题，
// 如实报 skipped，不悄悄烧 LLM。无人值守（automation 定时触发）为第一场景。
func (e *Engine) HealthcheckFlow(ctx context.Context, sess *model.Session, input string) (*protocol.Report, error) {
	topID, err := e.OpenFlowStep(ctx, sess, "workflow/healthcheck", "健康检查")
	if err != nil {
		return nil, err
	}

	// healthcheck 是主机检查器语义（A6）：只收 sysprobe 源基座域——k8sgpt 源的集群域
	// 走 patrol analyzerFirst 适配器（分区采集），不经此处的单次 run_analyzers。
	domains := e.basePatrolDomains()
	// 未声明域如实计入 skipped，不回落 LLM 全量（与 patrolAnalyzerFirst 的整体回落是两种语义）。
	groups, groupDomain, _, unmapped := e.collectAnalyzerGroups(domains, false)
	e.c.Publisher().Pub(sess.SessionID, sess.CaseID, &topID, eventbus.EventStepStarted, "info",
		map[string]any{"agent": "workflow/healthcheck", "groups": groups, "unmapped_domains": unmapped})

	rep := &protocol.Report{AgentName: "workflow/healthcheck", Domain: "健康检查",
		Symptom: SymptomLine(sess.Host, input), Scope: "in"}
	if len(groups) == 0 {
		rep.Conclusion = "无已声明的检查器映射（analyzers.yaml），健康检查未执行采集"
		rep.Confidence = protocol.ConfidenceLow
		rep.Summary = "健康检查未配置（包 analyzers.yaml 缺失），无事可报"
		e.finalizePatrolStep(ctx, sess, &topID, rep)
		return rep, nil
	}
	req := detPipeReq(sess, "workflow/healthcheck", topID, "发布后健康验证（确定性管道）")
	findings, analyzersRun, _, err := e.runSysprobeAnalyzers(ctx, req, sess.Host, groups)
	if err != nil {
		_, _ = repo.TransitionStep(ctx, e.c.Deps().DB, topID, stepRunning, stepFailed)
		e.c.Publisher().StepFinished(sess.SessionID, sess.CaseID, topID, "workflow/healthcheck", stepFailed)
		if pe, ok := err.(*analyzerParseError); ok {
			return nil, ekiterrors.Newf("健康检查输出不可解析: %s", pe.detail)
		}
		return nil, ekiterrors.Wrap(err, "健康检查采集失败")
	}

	byDomain := groupFindingsByDomain(findings, groupDomain)
	rep.Confidence = protocol.ConfidenceHigh
	if len(byDomain) == 0 {
		rep.Conclusion = fmt.Sprintf("发布后健康验证通过：确定性检查 %d 项零异常", analyzersRun)
		rep.Summary = "健康检查完成：零 findings（静默归档——无事不扰）"
		e.finalizePatrolStep(ctx, sess, &topID, rep)
		return rep, nil
	}
	// 有异常：涉事域解释子步（与巡检 analyzerFirst 同一解释约束，骨架见 explainInvolvedDomains）。
	results, disabled := e.explainInvolvedDomains(ctx, sess, &topID, "workflow/healthcheck",
		byDomain, domains, "发布后健康验证采集到 %d 条 findings")
	agg, _ := rpt.Aggregate("workflow/healthcheck", results)
	// 结论合议（spec §5 healthcheck 流）：零 findings 静默归档分支已在上面 return（零 LLM
	// 不合议）；健康检查无执行建议链路，recSource 不留痕，只落裁决+置信度。
	judgeRep := e.c.Adjudicator().RunVerdictJudge(ctx, sess, &topID, len(results)+1, "workflow/healthcheck", "healthcheck",
		input, "", results)
	merged := adjudicate.MergeJudge(judgeRep, &agg)
	merged.Symptom = rep.Symptom
	merged.Domain = "健康检查"
	merged.Summary += fmt.Sprintf("（发布后验证：%d 条 findings 涉 %d 域", len(findings), len(byDomain))
	if len(disabled) > 0 {
		merged.Summary += "，涉事域已停用跳过：" + strings.Join(disabled, "、")
	}
	merged.Summary += "）"
	// 确定性可视化：findings 按域分布饼图（与巡检 analyzer_first 同源同语义）。
	if c := findingsDomainChart("健康检查异常项分布", byDomain); c != nil {
		merged.Charts = rpt.MergeCharts(merged.Charts, []protocol.ChartSpec{*c})
	}
	e.finalizePatrolStep(ctx, sess, &topID, merged)
	return merged, nil
}

// runPackChain 包声明诊断链（编排链数据化 v2）：节点五类分派（agent/tool/condition/
// approval/notify，chain_nodes.go）+ 聚合报告；wantPlan 或聚合建议执行时自动衔接平台
// 治理闭环（planAndApprove：方案→风险评估→审批→执行→验证——治理环节不归链管）。
// 失败/被禁步骤降级占位不阻塞（bottom gate 已建行留痕）；人工闸门驳回 → 链终止、余下
// 节点 skip 留痕、报告如实注记。v1 链（无 type 的线性 agent 步骤）语义不变。
func (e *Engine) RunPackChain(ctx context.Context, sess *model.Session, input, rawInput string,
	ch *agents.ChainDef, wantPlan bool) (*protocol.Report, error) {
	topID, err := e.OpenFlowStep(ctx, sess, ch.Slug, "链")
	if err != nil {
		return nil, err
	}
	// ⭐ **v2 树模型已退役**（spec 2026-10-22 §5.9）：执行路径只保留图模型。
	//
	// 退役的形态是**响亮失败**而不是静默失效：v2 模板（存量）若还在库里，
	// 删掉树执行器后它本来会「解析得到但跑不了」——若这里也悄悄跳过，用户的工作流
	// 会「点了没反应」，是最难诊断的形态。故：**明确报错 + 给出修法**。
	//
	// 解析面（agents 侧 v2 解析/校验）**故意保留**：一次性迁移器要靠它把存量模板
	// 转成图（`bianque tool chain-migrate`）。
	if !ch.IsGraph() {
		return nil, ekiterrors.Newf("工作流 %s 是 v2 树模型，已退役：请先用迁移接口（/api/v1/chains/migrate）或 `bianque tool chain-migrate` 转成 v3 图模型", ch.Slug)
	}
	nodeCount := agents.ChainNodeCount(ch)
	e.c.Publisher().Pub(sess.SessionID, sess.CaseID, &topID, eventbus.EventStepStarted, "info",
		map[string]any{"agent": ch.Slug, "steps": nodeCount})

	st := &contract.ChainRunState{ChainSlug: ch.Slug, Input: input, Seq: 1}
	// 断点续跑面（批次三十八）：rawInput 的 hash 是断点身份（flowInput 含历史会漂移）。
	// 首个只读节点成功才建行；跑完/闸门终止即删行；编排被取消/停机打断则行保留，
	// 等用户以同链+同输入显式重跑时按 path+ref 复用已完成节点。
	//
	// 锚点口径分两代：v2 树模型用层级 path（"2/then/0"），图模型用 node_id（稳定，
	// 不随节点增删漂移）——见 liveGraphNodeIDs 注释。
	st.Graph = true
	live := liveGraphNodeIDs(ch.Graph)
	st.Resume, st.ResumeRow = e.loadChainResume(ctx, e.c.Deps().DB, sess.SessionID, ch.Slug, rawInput, live)
	// 执行面：图模型波次调度（分支表达在边上）。引擎路由（迁移 M1）：
	// chain.wf_engine=readonly 且链在只读子集 ⇒ runtime Workflow 执行；
	// 其余走既有图执行器。路由入口一次定死，运行中不回落（同任务禁双写）。
	execErr := e.execChain(ctx, sess, &topID, ch, st, rawInput)
	if execErr != nil {
		return nil, execErr // 取消/停机：锚点行保留，用户显式重跑时续
	}
	// 跑完（含人工闸门终止——重跑需重新触发，不沿用旧进度）：删锚点。
	// ctx 已取消时不删：接管/取消/停机下链会带降级报告快速走完余下节点并"正常"返回，
	// 这不是跑完——锚点必须保留，等用户以同链+同输入显式重跑时复用（批次三十八实弹：
	// CH-R 接管重跑场景曾因误删锚点拿不到 reused 事件）。
	if ctx.Err() == nil {
		e.clearChainResume(sess.SessionID)
	}
	chain := st.Chain

	report, recSource := rpt.Aggregate(ch.Slug, chain)
	if strings.TrimSpace(report.Conclusion) == "" {
		// 无报告产出节点（notify/approval-only 链等）聚合为空壳：终报至少如实交代
		// 链执行结果与失败语义（43 实弹 e2e 审批链：结论空、置信 high、0 证据）。
		report.Conclusion = chainEmptyConclusion(ch.Slug, nodeCount, st.Aborted)
		report.Confidence = protocol.ConfidenceMedium
		if strings.TrimSpace(report.Summary) == "" {
			report.Summary = report.Conclusion
		}
	}
	// ③' 结论合议（spec 2026-09-15-verdict-judge-design §5）：输入=链上各步原始报告；
	// reject 了建议来源报告时阻塞自动进方案（唯一「牙齿」，dispute 仅钳置信度）；
	// 合议报告进 chain artifacts——wantPlan 显式要方案时方案环节可见裁决。
	judgeRep := e.c.Adjudicator().RunVerdictJudge(ctx, sess, &topID, st.Seq+1, ch.Slug, "pack_chain", input, recSource, chain)
	if judgeRep != nil {
		chain = append(chain, *judgeRep)
	}
	hasExec := report.Recommendation != nil && report.Recommendation.Action != protocol.ActionNone
	if st.Aborted != "" {
		hasExec = false // 链被人工闸门终止：绝不自动进方案
	} else if hasExec && adjudicate.JudgeBlocksAutoExec(judgeRep, recSource) {
		hasExec = false
	}
	// 裁决选边（批次一百二十八）：dispute 场景把被采信报告的执行建议换入聚合（reject
	// 保持阻塞不选边，牙齿不被中和），recSource 随选边更新——下游 dispute 钳制随新
	// 来源（verdict_judged 事件先于选边发布，provenance 以终报 summary/followups 为准，
	// 批次一百三十一勘误）；必须在阻塞判定之后、mergeJudge 之前（orig 携带被采信建议）。
	// chain 此刻已含合议报告：候选循环显式排除合议自身（批次一百三十一，无执行权防御）。
	recSource = adjudicate.ApplyJudgeEndorsement(&report, judgeRep, chain, recSource)
	base := report // 原始链聚合快照（concludeFlow 的 planBase）
	report = *adjudicate.MergeJudge(judgeRep, &report)
	report.Symptom = SymptomLine(sess.Host, input)
	if st.Aborted != "" {
		report.Summary = strings.TrimSpace(report.Summary) + "；【链终止】" + st.Aborted
		report.NeedsFollowup = append(report.NeedsFollowup, st.Aborted+"（人工闸门语义，重跑链需重新触发）")
		// 批次一百二十七：结构化接力指令与 needs_followup 字符串双写过渡。
		report.Followups = append(report.Followups, protocol.Followup{
			By:   st.ChainSlug,
			What: "重跑链需重新触发（人工闸门语义）",
			Why:  st.Aborted,
		})
	}
	e.FinalizeStepReport(ctx, sess, topID, ch.Slug, &report,
		map[string]any{"confidence": report.Confidence, "evidence": len(report.Evidence)})

	// 收尾（concludeFlow 共用骨架）：report 已是合并形态（上方环节收尾/链终止修饰
	// 所需）；planBase 快照传原始链聚合——finalizeWithPlan 内部统一 mergeJudge，传
	// 已合并产物会让 judge 证据在终局重复一份。
	return e.concludeFlow(ctx, sess, input, chain, judgeRep,
		&report, &base, recSource, wantPlan, hasExec)
}

// trimPatrolDomains 巡检域裁剪：输入命中哪些专家的症状词就只巡哪些域；
// 无命中（真全身体检）或全域命中 → 原样全量。symptoms 允许泛词，作裁剪判据正合适；
// 路由层已保证进巡检的输入不含强域意图（强域词在更高优先级直派专家），这里兜的是
// LLM 语义面把单域查询误判进巡检的场景。
func trimPatrolDomains(tbl *agents.RoutingTable, input string, domains []contract.FanoutChild) []contract.FanoutChild {
	lower := strings.ToLower(input)
	var hit []contract.FanoutChild
	for _, c := range domains {
		if tbl.SymptomsHit(c.Slug, lower) {
			hit = append(hit, c)
		}
	}
	if len(hit) == 0 || len(hit) == len(domains) {
		return domains
	}
	return hit
}

// FilterDisabled 插拔闸门 3（扇出构建）：被禁成员直接剔除，返回跳过清单供报告标注
// （巡检 5 域禁 2 域跑 3 域；spec §4）。
func (e *Engine) FilterDisabled(ctx context.Context, children []contract.FanoutChild) ([]contract.FanoutChild, []string) {
	var kept []contract.FanoutChild
	var skipped []string
	for _, c := range children {
		if !contract.ExpertEnabled(ctx, e.c.Deps(), c.Slug) {
			skipped = append(skipped, c.Slug)
			continue
		}
		kept = append(kept, c)
	}
	return kept, skipped
}

// detPipeReq 确定性管道（巡检采集 / 发布后健康验证）的 RunRequest 构造：会话派生字段
// 单源。此前两处各抄一份，批次三百四十补 Cluster（集群变体解析同语义）时必须两处
// 同改——「漏一处即行为分叉」已真实发生过一次，故收成单源。LLM 环节面不走本函数
// （steps_llm.go 的构造多出 thinking/选模档案/注入视图等一整套 LLM 专属字段）。
func detPipeReq(sess *model.Session, slug string, stepID uint64, instruction string) runner.RunRequest {
	return runner.RunRequest{AgentSlug: slug, CaseID: sess.CaseID, SessionID: sess.SessionID,
		Depth: 1, StepID: stepID, Instruction: instruction, Host: sess.Host,
		Cluster: sess.Cluster, PolicyMode: sess.PolicyMode}
}

// chainEmptyConclusion 无报告产出节点链的终报结论兜底（notify/approval-only 链
// 聚合后结论为空时）：如实交代链执行结果，不产出空白结论空壳。
func chainEmptyConclusion(slug string, nodeCount int, aborted string) string {
	if a := strings.TrimSpace(aborted); a != "" {
		return "链 " + slug + " 已终止：" + a
	}
	return fmt.Sprintf("链 %s 执行完成（共 %d 个节点，无诊断报告产出节点）", slug, nodeCount)
}
