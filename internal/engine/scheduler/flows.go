package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// 编排流：单 agent 直派 / 故障链 / 巡检 / 包声明诊断链。

// simpleAgentFlow 单 agent 直派（ask-ops / security-assistant，P0/P4）。
func (s *Scheduler) simpleAgentFlow(ctx context.Context, sess *model.Session, slug, input string) (*protocol.Report, error) {
	_, report, err := s.runAgentStep(ctx, sess, nil, 1, "ops-scheduler", slug, "readonly", input, 1, nil)
	if err != nil {
		return nil, err
	}
	return report, nil
}

// faultChain 故障诊断链（确定性编排）：并行专业诊断 → N→1 聚合 → 方案 → 审批 → 执行 → 验证。
func (s *Scheduler) faultChain(ctx context.Context, sess *model.Session, input string, wantPlan bool) (*protocol.Report, error) {
	// ① 诊断环节（readonly；workflow/fault-diagnosis 作为聚合者）。
	diagStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		Seq: 1, AgentSlug: "workflow/fault-diagnosis", StepType: "readonly", Depth: 1, Status: "created"}
	if err := repo.CreateStep(ctx, s.d().DB, diagStep); err != nil {
		return nil, fmt.Errorf("创建诊断环节失败: %w", err)
	}
	diagID := diagStep.ID
	_, _ = repo.TransitionStep(ctx, s.d().DB, diagID, "created", "running")
	s.pub(sess.SessionID, sess.CaseID, &diagID, eventbus.EventStepStarted, "info", map[string]any{"agent": "workflow/fault-diagnosis"})

	// 【专项诊断】前缀是 mock 分派嗅探标记（llm/mock.go），不得改动字面。
	children, _ := s.filterDisabled([]fanoutChild{
		{"specialists/memory-analysis", "【专项诊断】内存维度专项检查：" + input},
		{"specialists/io-analysis", "【专项诊断】IO 与存储维度专项检查：" + input},
		{"specialists/network-analysis", "【专项诊断】网络维度专项检查：" + input},
		{"platform/ask-ops", "【专项诊断】采集与问题相关的性能快照、日志与进程事实：" + input},
	})
	results := make([]protocol.Report, len(children))
	var wg sync.WaitGroup
	for i, c := range children {
		wg.Add(1)
		go func(i int, c fanoutChild) {
			defer wg.Done()
			results[i] = *s.runFanoutChild(ctx, sess, &diagID, i+1,
				"workflow/fault-diagnosis", c.slug, "readonly", c.instruction, 2)
		}(i, c)
	}
	wg.Wait()

	diagReport, diagRecSource := Aggregate("workflow/fault-diagnosis", results)
	diagReport.Symptom = "检测对象：" + sess.Host + "。" + input
	if raw, err := json.Marshal(diagReport); err == nil {
		_ = repo.SetStepReport(ctx, s.d().DB, diagID, raw)
	}
	_, _ = repo.TransitionStep(ctx, s.d().DB, diagID, "running", "succeeded")
	s.pubStepFinished(sess.SessionID, sess.CaseID, diagID, "workflow/fault-diagnosis", "succeeded")
	s.pub(sess.SessionID, sess.CaseID, &diagID, eventbus.EventReportValidated, "info",
		map[string]any{"confidence": diagReport.Confidence, "evidence": len(diagReport.Evidence)})

	// ② 日志时间线环节（故障链标配：时间线证据是根因/方案的公共输入）。
	chain := []protocol.Report{diagReport}
	if _, rep, err := s.runAgentStep(ctx, sess, &diagID, 5, "workflow/fault-diagnosis",
		"workflow/log-analysis", "readonly", "重建本案例相关事件时间线，提取错误级日志关键证据", 2, []protocol.Report{diagReport}); err == nil && rep != nil {
		chain = append(chain, *rep)
	}
	// ③ 根因环节（wantPlan 或已有可执行建议时执行：假设→证伪→定论）。
	hasExec := diagReport.Recommendation != nil && diagReport.Recommendation.Action != protocol.ActionNone
	if wantPlan || hasExec {
		if _, rep, err := s.runAgentStep(ctx, sess, &diagID, 6, "workflow/fault-diagnosis",
			"workflow/rootcause-analysis", "readonly", "基于诊断聚合与事件时间线定论根因（假设→证伪→定论）", 2, chain); err == nil && rep != nil {
			chain = append(chain, *rep)
		}
	}

	// ③' 结论合议（spec 2026-09-15-verdict-judge-design §5）：输入=各专家原始报告
	//（非聚合报告——逐份独立置信度与结论正是合议对象）+ 时间线 + 根因；门不过/失败
	// 返回 nil=现状逐字节。recSource 随事件留痕（spec §8 契约），并作 reject/dispute 判据。
	judgeInput := append(append([]protocol.Report{}, results...), chain[1:]...)
	judgeRep := s.runVerdictJudge(ctx, sess, &diagID, 7, "workflow/fault-diagnosis", FlowFaultChain,
		input, diagRecSource, judgeInput)
	if judgeRep != nil {
		chain = append(chain, *judgeRep) // 合议报告进 chain artifacts：wantPlan 显式要方案时方案环节可见裁决
	}

	// ④ 方案环节判据 = 用户意图（wantPlan）或诊断给出可执行建议；合议 reject 了建议
	// 来源报告时阻塞自动进方案（唯一「牙齿」），dispute 仅钳置信度。
	// （diagReport 自 ③ 起未再变化，hasExec 判据沿用。）
	if hasExec && judgeBlocksAutoExec(judgeRep, diagRecSource) {
		hasExec = false
	}
	if !wantPlan && !hasExec {
		final := mergeJudge(judgeRep, &diagReport)
		// 否决留痕（2026-09-15 审查修复）：注记必须写在 mergeJudge 之后的存活报告上——
		// mergeJudge 的 Summary/NeedsFollowup 取自合议报告（out := *judge），写在 diagReport
		// 上到不了最终报告（死副作用）。留痕条件与门禁同源（同一 judgeBlocksAutoExec 判定）。
		if judgeBlocksAutoExec(judgeRep, diagRecSource) {
			final.Summary = strings.TrimSpace(final.Summary) +
				"；【合议否决】执行建议来源报告未被采信，未自动进入方案（理由见 verdicts）"
			final.NeedsFollowup = append(final.NeedsFollowup, "合议否决执行建议，补采核实后再议（见 verdicts 否决理由）")
		}
		applyDisputeCap(final, judgeRep, diagRecSource)
		return final, nil
	}
	plan, err := s.planAndApprove(ctx, sess, input, chain)
	if err != nil {
		return nil, err
	}
	// ⑤ 汇总：以方案为中心，附诊断证据；合议已在 mergeJudge 内合并其证据与 executed_steps。
	final := mergeJudge(judgeRep, plan)
	final.Evidence = append(append([]protocol.Evidence{}, diagReport.Evidence...), final.Evidence...)
	// 诊断段 executed_steps 保持前序合并（与诊断证据同语义；judge=nil fail-open/门关时
	// mergeJudge 只拷 plan，丢 diag 段即行为回归——审查 Important-1 修复）。
	final.ExecutedSteps = append(append(protocol.StringList{}, diagReport.ExecutedSteps...), final.ExecutedSteps...)
	applyDisputeCap(final, judgeRep, diagRecSource)
	return final, nil
}

// MCPSysprobe 确定性巡检分析器 server 名（mcp.servers 键 = bianque-tools catalog 注册名）。
const MCPSysprobe = "sysprobe"

// unwrapMCPText 兼容两层返回形态：InvokableRun 直返 MCP CallToolResult 信封
// （{"content":[{"type":"text","text":"<业务JSON>"}]}）或已解包的裸 JSON——取最内层文本。
func unwrapMCPText(out string) string {
	var wrap struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal([]byte(out), &wrap); err == nil && len(wrap.Content) > 0 && wrap.Content[0].Text != "" {
		return wrap.Content[0].Text
	}
	return out
}

// patrolDomains 巡检扇出域清单（patrolFlow / healthcheckFlow 共用；裁剪词表在 agents.yaml）。
// 【专项诊断】前缀是 mock 分派嗅探标记（llm/mock.go）——巡检两条路径与健康检查的解释
// 子步指令同源于此，一处加标记三处生效（合议低置信夹具依赖），不得改动字面。
// patrolDomains 巡检域清单：平台 4 域固定；装了 k8s-pack（Registry 声明 k8sgpt 检查源，
// A7 检查源适配器）且 k8sgpt server 真实装配（pool 在列、未被运行时禁用）时追加 K8s
// 集群域——双门缺一不接：只看包声明会让无 k8sgpt 的环境多出一个必然失败的巡检域
// （实弹 2026-09-19：oo/k8s 树合并后 e2e 巡检域数 4→5 即此因）。
func (s *Scheduler) patrolDomains() []fanoutChild {
	domains := s.basePatrolDomains()
	if s.d().Reg != nil && s.d().Reg.AnalyzerSource("specialists/k8s-health") == "k8sgpt" && s.k8sgptWired() {
		domains = append(domains,
			fanoutChild{"specialists/k8s-health", "【专项诊断】K8s 集群维度巡检：workload/节点/配置异常"})
	}
	return domains
}

// k8sgptWired k8sgpt server 是否真实装配：pool 在列（conf enabled）且未被页面运行时禁用。
func (s *Scheduler) k8sgptWired() bool {
	if s.d().Pool == nil || s.d().MCPDisabled["k8sgpt"] {
		return false
	}
	for _, name := range s.d().Pool.Servers() {
		if name == "k8sgpt" {
			return true
		}
	}
	return false
}

// basePatrolDomains 平台基座 4 域（sysprobe 检查源；healthcheck/patrol 共用基座）。
func (s *Scheduler) basePatrolDomains() []fanoutChild {
	return []fanoutChild{
		{"specialists/security-assistant", "【专项诊断】安全基线巡检：security-switch/SELinux/审计/认证/SSH 配置"},
		{"specialists/memory-analysis", "【专项诊断】内存维度巡检"},
		{"specialists/io-analysis", "【专项诊断】IO 与存储维度巡检"},
		{"specialists/network-analysis", "【专项诊断】网络维度巡检"},
	}
}

// patrolFlow 巡检编排（P1 第二入口）：并行多域只读采集 → 异常项聚合。
// A1 analyzerFirst（spec 2026-09-14-aiops-uplift-design §1）：裁剪后所有域都声明了
// 检查器组时先跑 sysprobe 采集结构化 findings——全空直出「无异常」（零 LLM）；有异常
// 仅对涉事域 fanout 解释子步（findings 是证据不是结论，解释禁止新增）。未声明映射 /
// sysprobe 不可达 → 回落存量全量路径（逐字节现状，存量包零破坏）。
func (s *Scheduler) patrolFlow(ctx context.Context, sess *model.Session, input string) (*protocol.Report, error) {
	patrolStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		Seq: 1, AgentSlug: "workflow/system-patrol", StepType: "readonly", Depth: 1, Status: "created"}
	if err := repo.CreateStep(ctx, s.d().DB, patrolStep); err != nil {
		return nil, fmt.Errorf("创建巡检环节失败: %w", err)
	}
	patrolID := patrolStep.ID
	_, _ = repo.TransitionStep(ctx, s.d().DB, patrolID, "created", "running")

	domains := s.patrolDomains()
	// 巡检域裁剪：单域问题不值得全身体检（实弹复盘 2026-09-09：LLM 把"负载曲线"判进
	// 巡检入口，5 域全量 248k tok 换一份相关报告）。词表 = agents.yaml symptoms，无硬编码。
	trimmed := trimPatrolDomains(s.d().Reg.Routing(), input, domains)
	if s.d().AnalyzerFirst {
		if rep, ok := s.patrolAnalyzerFirst(ctx, sess, &patrolID, trimmed, input); ok {
			return rep, nil
		}
	}
	children := append([]fanoutChild{{"platform/ask-ops", "巡检采集：性能快照、系统清单、日志设施状态。巡检诉求：" + input}},
		trimmed...)
	children, patrolSkipped := s.filterDisabled(children)
	// 裁剪留痕：实际要跑的子域清单随 step_started 落台账——审计时看得出巡检为何只有 N 个子环节。
	domainsRun := make([]string, len(children))
	for i, c := range children {
		domainsRun[i] = c.slug
	}
	s.pub(sess.SessionID, sess.CaseID, &patrolID, eventbus.EventStepStarted, "info",
		map[string]any{"agent": "workflow/system-patrol", "domains": domainsRun})
	results := make([]protocol.Report, len(children))
	var wg sync.WaitGroup
	for i, c := range children {
		wg.Add(1)
		go func(i int, c fanoutChild) {
			defer wg.Done()
			results[i] = *s.runFanoutChild(ctx, sess, &patrolID, i+1,
				"workflow/system-patrol", c.slug, "readonly", c.instruction, 2)
		}(i, c)
	}
	wg.Wait()

	report, _ := Aggregate("workflow/system-patrol", results)
	// ③' 结论合议（spec 2026-09-15-verdict-judge-design §5）：巡检无执行建议链路，
	// recSource 不留痕（reject 无门禁效果，只落裁决+置信度）；mergeJudge 后走既有收尾。
	judgeRep := s.runVerdictJudge(ctx, sess, &patrolID, len(children)+1, "workflow/system-patrol", "patrol",
		input, "", results)
	report = *mergeJudge(judgeRep, &report)
	report.Symptom = "检测对象：" + sess.Host + "。" + input
	report.Domain = "巡检"
	if len(patrolSkipped) > 0 {
		report.Summary += "（已停用跳过：" + strings.Join(patrolSkipped, "、") + "）"
	}
	s.finalizePatrolStep(ctx, sess, &patrolID, &report)
	return &report, nil
}

// patrolAnalyzerFirst A1 确定性巡检路径：一次 run_analyzers 采集 → 零 findings 直出无异常
// （零 LLM）；有 findings 仅对涉事域 fanout 解释子步。返回 ok=false 表示回落存量全量路径
// （域未全声明映射 / sysprobe 不可达 / 输出不可解析——回落是特性不是错误，留痕即可）。
func (s *Scheduler) patrolAnalyzerFirst(ctx context.Context, sess *model.Session, patrolID *uint64,
	domains []fanoutChild, input string) (*protocol.Report, bool) {
	// 按检查源分区（A7 检查源适配器，决策点 5）：sysprobe 域共用一次 run_analyzers；
	// k8sgpt 域走 analyze（经 mapK8sgptFindings 映射统一 Finding 信封）。任一源失败
	// → 整体回落全量路径（回落是特性不是错误，留痕即可）。
	groupSet := map[string]bool{}
	groupDomain := map[string]string{}
	groupSource := map[string]string{}
	for _, d := range domains {
		gs := s.d().Reg.AnalyzerGroups(d.slug)
		if len(gs) == 0 {
			return nil, false // 有域未声明检查器 → 部分映射会造成检查盲区，整体回落
		}
		src := s.d().Reg.AnalyzerSource(d.slug)
		for _, g := range gs {
			if !groupSet[g] {
				groupSet[g] = true
				groupDomain[g] = d.slug
				groupSource[g] = src
			}
		}
	}
	if len(groupSet) == 0 {
		return nil, false
	}
	groups := make([]string, 0, len(groupSet))
	for g := range groupSet {
		groups = append(groups, g)
	}
	sort.Strings(groups)
	req := runner.RunRequest{AgentSlug: "workflow/system-patrol", CaseID: sess.CaseID, SessionID: sess.SessionID,
		Depth: 1, StepID: *patrolID, Instruction: "确定性巡检采集（分析器面）", Host: sess.Host, PolicyMode: sess.PolicyMode}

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
		args, _ := json.Marshal(map[string]any{"host": sess.Host, "groups": sysprobeGroups})
		out, err := s.d().Runner.InvokeTool(ctx, req, MCPSysprobe, "run_analyzers", string(args))
		if err != nil {
			s.logf("session=%s 巡检分析器面不可用，回落全量路径: %v", sess.SessionID, err)
			return nil, false
		}
		out = unwrapMCPText(out)
		var env struct {
			Error    string              `json:"error"`
			Run      int                 `json:"analyzers_run"`
			Findings []patrolFinding     `json:"findings"`
			Errors   []map[string]string `json:"errors"`
		}
		if jerr := json.Unmarshal([]byte(out), &env); jerr != nil || env.Error != "" {
			s.logf("session=%s 巡检分析器输出不可解析，回落全量路径: err=%v out=%.200s", sess.SessionID, jerr, out)
			return nil, false
		}
		analyzersRun = env.Run
		analyzersSkipped = len(env.Errors)
		findings = append(findings, env.Findings...)
	}
	if len(k8sgptGroups) > 0 {
		out, err := s.d().Runner.InvokeTool(ctx, req, MCPK8sgpt, "analyze", `{"explain":false}`)
		if err != nil {
			s.logf("session=%s k8sgpt 检查源不可用，回落全量路径: %v", sess.SessionID, err)
			return nil, false
		}
		fs, ok := mapK8sgptFindings(unwrapMCPText(out), k8sgptGroups)
		if !ok {
			s.logf("session=%s k8sgpt 输出不可解析，回落全量路径: out=%.200s", sess.SessionID, unwrapMCPText(out))
			return nil, false
		}
		findings = append(findings, fs...)
		analyzersRun += len(k8sgptGroups) // k8sgpt 一次 analyze 扫全组，按组计数对齐「检查 N 项」口径
	}
	// 采集成功：此刻才落 analyzer_first 环节头（裁剪域清单/检查器组随台账可审计）。
	modeDomains := make([]string, 0, len(domains))
	for _, d := range domains {
		modeDomains = append(modeDomains, d.slug)
	}
	s.pub(sess.SessionID, sess.CaseID, patrolID, eventbus.EventStepStarted, "info",
		map[string]any{"agent": "workflow/system-patrol", "domains": modeDomains,
			"mode": "analyzer_first", "groups": groups})

	// findings 按域归并：只解释涉事域（组键由检查源自带，映射回声明域）。
	byDomain := map[string][]patrolFinding{}
	for _, f := range findings {
		if slug, ok := groupDomain[f.Group]; ok {
			byDomain[slug] = append(byDomain[slug], f)
		}
	}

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
			Symptom:    "检测对象：" + sess.Host + "。" + input,
			Conclusion: fmt.Sprintf("确定性检查器 %d 项全部通过，未发现异常", analyzersRun-analyzersSkipped),
			Confidence: protocol.ConfidenceHigh,
			Summary:    "巡检完成：检查器面零异常" + summaryNote,
			Scope:      "in",
		}
		s.finalizePatrolStep(ctx, sess, patrolID, rep)
		return rep, true
	}
	summaryNote += fmt.Sprintf("，%d 条 findings 涉 %d 域）", len(findings), len(byDomain))

	instrBySlug := map[string]string{}
	for _, d := range domains {
		instrBySlug[d.slug] = d.instruction
	}
	var enabled []fanoutChild
	for slug := range byDomain {
		enabled = append(enabled, fanoutChild{slug: slug, instruction: instrBySlug[slug]})
	}
	enabled, disabled := s.filterDisabled(enabled)
	for i, c := range enabled {
		fj, _ := json.Marshal(byDomain[c.slug])
		instr := fmt.Sprintf("%s。确定性检查器已采集到 %d 条结构化 findings（JSON 附后，是证据不是结论）：逐条解释其根因与影响，结论必须逐条对应 analyzer_id，禁止新增 findings 之外的异常；输出统一报告 JSON。\n%s",
			c.instruction, len(byDomain[c.slug]), fj)
		results = append(results, *s.runFanoutChild(ctx, sess, patrolID, i+1,
			"workflow/system-patrol", c.slug, "readonly", instr, 2))
	}
	report, _ := Aggregate("workflow/system-patrol", results)
	// 结论合议（spec §5 patrol 流）：仅解释聚合后（零 findings 直出分支在上面已 return，
	// 保持零 LLM 卖点）；recSource 同全量路径不留痕。
	judgeRep := s.runVerdictJudge(ctx, sess, patrolID, len(enabled)+1, "workflow/system-patrol", "patrol",
		input, "", results)
	report = *mergeJudge(judgeRep, &report)
	report.Symptom = "检测对象：" + sess.Host + "。" + input
	report.Domain = "巡检"
	report.Summary += summaryNote
	if len(disabled) > 0 {
		report.Summary += "（涉事域已停用跳过：" + strings.Join(disabled, "、") + "）"
	}
	s.finalizePatrolStep(ctx, sess, patrolID, &report)
	return &report, true
}

// finalizePatrolStep 巡检终态收尾（两条路径共用）：报告落库 + 环节终态 + 事件发布。
func (s *Scheduler) finalizePatrolStep(ctx context.Context, sess *model.Session, patrolID *uint64, report *protocol.Report) {
	if raw, err := json.Marshal(report); err == nil {
		_ = repo.SetStepReport(ctx, s.d().DB, *patrolID, raw)
	}
	_, _ = repo.TransitionStep(ctx, s.d().DB, *patrolID, "running", "succeeded")
	s.pubStepFinished(sess.SessionID, sess.CaseID, *patrolID, "workflow/system-patrol", "succeeded")
	s.pub(sess.SessionID, sess.CaseID, patrolID, eventbus.EventReportValidated, "info",
		map[string]any{"confidence": report.Confidence, "anomalies": len(report.Evidence)})
}

// healthcheckFlow A6 发布后健康验证入口（entry=healthcheck，spec
// 2026-09-14-aiops-uplift-design §6，HolmesGPT Operator 模式对应物）：全组检查器采集
// （仅已声明 analyzers.yaml 的域）→ 零 findings 静默 succeeded（无事不扰，降噪核心）；
// 有 findings 涉事域解释子步。不经意图路由、无 LLM 回落路径——配置不全是配置问题，
// 如实报 skipped，不悄悄烧 LLM。无人值守（automation 定时触发）为第一场景。
func (s *Scheduler) healthcheckFlow(ctx context.Context, sess *model.Session, input string) (*protocol.Report, error) {
	top := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		Seq: 1, AgentSlug: "workflow/healthcheck", StepType: "readonly", Depth: 1, Status: "created"}
	if err := repo.CreateStep(ctx, s.d().DB, top); err != nil {
		return nil, fmt.Errorf("创建健康检查环节失败: %w", err)
	}
	topID := top.ID
	_, _ = repo.TransitionStep(ctx, s.d().DB, topID, "created", "running")

	// healthcheck 是主机检查器语义（A6）：只收 sysprobe 源基座域——k8sgpt 源的集群域
	// 走 patrol analyzerFirst 适配器（分区采集），不经此处的单次 run_analyzers。
	domains := s.basePatrolDomains()
	groupSet := map[string]bool{}
	groupDomain := map[string]string{}
	unmapped := 0
	for _, d := range domains {
		gs := s.d().Reg.AnalyzerGroups(d.slug)
		if len(gs) == 0 {
			unmapped++
			continue // 未声明域如实计入 skipped，不回落 LLM 全量
		}
		for _, g := range gs {
			groupSet[g] = true
			groupDomain[g] = d.slug
		}
	}
	groups := make([]string, 0, len(groupSet))
	for g := range groupSet {
		groups = append(groups, g)
	}
	sort.Strings(groups)
	s.pub(sess.SessionID, sess.CaseID, &topID, eventbus.EventStepStarted, "info",
		map[string]any{"agent": "workflow/healthcheck", "groups": groups, "unmapped_domains": unmapped})

	rep := &protocol.Report{AgentName: "workflow/healthcheck", Domain: "健康检查",
		Symptom: "检测对象：" + sess.Host + "。" + input, Scope: "in"}
	if len(groups) == 0 {
		rep.Conclusion = "无已声明的检查器映射（analyzers.yaml），健康检查未执行采集"
		rep.Confidence = protocol.ConfidenceLow
		rep.Summary = "健康检查未配置（包 analyzers.yaml 缺失），无事可报"
		s.finalizePatrolStep(ctx, sess, &topID, rep)
		return rep, nil
	}
	args, _ := json.Marshal(map[string]any{"host": sess.Host, "groups": groups})
	req := runner.RunRequest{AgentSlug: "workflow/healthcheck", CaseID: sess.CaseID, SessionID: sess.SessionID,
		Depth: 1, StepID: topID, Instruction: "发布后健康验证（确定性管道）", Host: sess.Host, PolicyMode: sess.PolicyMode}
	out, err := s.d().Runner.InvokeTool(ctx, req, MCPSysprobe, "run_analyzers", string(args))
	if err != nil {
		_, _ = repo.TransitionStep(ctx, s.d().DB, topID, "running", "failed")
		s.pubStepFinished(sess.SessionID, sess.CaseID, topID, "workflow/healthcheck", "failed")
		return nil, fmt.Errorf("健康检查采集失败: %w", err)
	}
	out = unwrapMCPText(out)
	var env struct {
		Error    string `json:"error"`
		Run      int    `json:"analyzers_run"`
		Findings []struct {
			AnalyzerID string `json:"analyzer_id"`
			Group      string `json:"group"`
			Severity   int    `json:"severity"`
			Title      string `json:"title"`
			Evidence   string `json:"evidence"`
			Suggestion string `json:"suggestion"`
		} `json:"findings"`
		Errors []map[string]string `json:"errors"`
	}
	if jerr := json.Unmarshal([]byte(out), &env); jerr != nil || env.Error != "" {
		_, _ = repo.TransitionStep(ctx, s.d().DB, topID, "running", "failed")
		s.pubStepFinished(sess.SessionID, sess.CaseID, topID, "workflow/healthcheck", "failed")
		return nil, fmt.Errorf("健康检查输出不可解析: err=%v out=%.200s", jerr, out)
	}

	byDomain := map[string][]struct {
		AnalyzerID string `json:"analyzer_id"`
		Group      string `json:"group"`
		Severity   int    `json:"severity"`
		Title      string `json:"title"`
		Evidence   string `json:"evidence"`
		Suggestion string `json:"suggestion"`
	}{}
	for _, f := range env.Findings {
		if slug, ok := groupDomain[f.Group]; ok {
			byDomain[slug] = append(byDomain[slug], f)
		}
	}
	rep.Confidence = protocol.ConfidenceHigh
	if len(byDomain) == 0 {
		rep.Conclusion = fmt.Sprintf("发布后健康验证通过：确定性检查 %d 项零异常", env.Run)
		rep.Summary = "健康检查完成：零 findings（静默归档——无事不扰）"
		s.finalizePatrolStep(ctx, sess, &topID, rep)
		return rep, nil
	}
	// 有异常：涉事域解释子步（与巡检 analyzerFirst 同一解释约束）。
	instrBySlug := map[string]string{}
	for _, d := range domains {
		instrBySlug[d.slug] = d.instruction
	}
	var enabled []fanoutChild
	for slug := range byDomain {
		enabled = append(enabled, fanoutChild{slug: slug, instruction: instrBySlug[slug]})
	}
	enabled, disabled := s.filterDisabled(enabled)
	var results []protocol.Report
	for i, c := range enabled {
		fj, _ := json.Marshal(byDomain[c.slug])
		instr := fmt.Sprintf("%s。发布后健康验证采集到 %d 条 findings（JSON 附后，是证据不是结论）：逐条解释其根因与影响，结论必须逐条对应 analyzer_id，禁止新增 findings 之外的异常；输出统一报告 JSON。\n%s",
			c.instruction, len(byDomain[c.slug]), fj)
		results = append(results, *s.runFanoutChild(ctx, sess, &topID, i+1,
			"workflow/healthcheck", c.slug, "readonly", instr, 2))
	}
	agg, _ := Aggregate("workflow/healthcheck", results)
	// 结论合议（spec §5 healthcheck 流）：零 findings 静默归档分支已在上面 return（零 LLM
	// 不合议）；健康检查无执行建议链路，recSource 不留痕，只落裁决+置信度。
	judgeRep := s.runVerdictJudge(ctx, sess, &topID, len(enabled)+1, "workflow/healthcheck", "healthcheck",
		input, "", results)
	merged := mergeJudge(judgeRep, &agg)
	merged.Symptom = rep.Symptom
	merged.Domain = "健康检查"
	merged.Summary += fmt.Sprintf("（发布后验证：%d 条 findings 涉 %d 域", len(env.Findings), len(byDomain))
	if len(disabled) > 0 {
		merged.Summary += "，涉事域已停用跳过：" + strings.Join(disabled, "、")
	}
	merged.Summary += "）"
	s.finalizePatrolStep(ctx, sess, &topID, merged)
	return merged, nil
}

// runPackChain 包声明诊断链（编排链数据化 v2）：节点五类分派（agent/tool/condition/
// approval/notify，chain_nodes.go）+ 聚合报告；wantPlan 或聚合建议执行时自动衔接平台
// 治理闭环（planAndApprove：方案→风险评估→审批→执行→验证——治理环节不归链管）。
// 失败/被禁步骤降级占位不阻塞（bottom gate 已建行留痕）；人工闸门驳回 → 链终止、余下
// 节点 skip 留痕、报告如实注记。v1 链（无 type 的线性 agent 步骤）语义不变。
func (s *Scheduler) runPackChain(ctx context.Context, sess *model.Session, input string,
	ch *agents.ChainDef, wantPlan bool) (*protocol.Report, error) {
	top := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		Seq: 1, AgentSlug: ch.Slug, StepType: "readonly", Depth: 1, Status: "created"}
	if err := repo.CreateStep(ctx, s.d().DB, top); err != nil {
		return nil, fmt.Errorf("创建链环节失败: %w", err)
	}
	topID := top.ID
	_, _ = repo.TransitionStep(ctx, s.d().DB, topID, "created", "running")
	s.pub(sess.SessionID, sess.CaseID, &topID, eventbus.EventStepStarted, "info",
		map[string]any{"agent": ch.Slug, "steps": agents.FlattenChainSteps(ch.Steps)})

	st := &chainRunState{chainSlug: ch.Slug, input: input, seq: 1}
	if err := s.execChainSteps(ctx, sess, &topID, ch.Steps, st); err != nil {
		return nil, err
	}
	chain := st.chain

	report, recSource := Aggregate(ch.Slug, chain)
	// ③' 结论合议（spec 2026-09-15-verdict-judge-design §5）：输入=链上各步原始报告；
	// reject 了建议来源报告时阻塞自动进方案（唯一「牙齿」，dispute 仅钳置信度）；
	// 合议报告进 chain artifacts——wantPlan 显式要方案时方案环节可见裁决。
	judgeRep := s.runVerdictJudge(ctx, sess, &topID, st.seq+1, ch.Slug, "pack_chain", input, recSource, chain)
	if judgeRep != nil {
		chain = append(chain, *judgeRep)
	}
	hasExec := report.Recommendation != nil && report.Recommendation.Action != protocol.ActionNone
	if st.aborted != "" {
		hasExec = false // 链被人工闸门终止：绝不自动进方案
	} else if hasExec && judgeBlocksAutoExec(judgeRep, recSource) {
		hasExec = false
	}
	report = *mergeJudge(judgeRep, &report)
	report.Symptom = "检测对象：" + sess.Host + "。" + input
	if st.aborted != "" {
		report.Summary = strings.TrimSpace(report.Summary) + "；【链终止】" + st.aborted
		report.NeedsFollowup = append(report.NeedsFollowup, st.aborted+"（人工闸门语义，重跑链需重新触发）")
	}
	if raw, err := json.Marshal(report); err == nil {
		_ = repo.SetStepReport(ctx, s.d().DB, topID, raw)
	}
	_, _ = repo.TransitionStep(ctx, s.d().DB, topID, "running", "succeeded")
	s.pubStepFinished(sess.SessionID, sess.CaseID, topID, ch.Slug, "succeeded")
	s.pub(sess.SessionID, sess.CaseID, &topID, eventbus.EventReportValidated, "info",
		map[string]any{"confidence": report.Confidence, "evidence": len(report.Evidence)})

	if !wantPlan && !hasExec {
		// 否决留痕（2026-09-15 审查修复）：与 faultChain 同语义同句式——注记写在
		// mergeJudge 之后的存活报告上，条件与门禁同源（同一 judgeBlocksAutoExec 判定）；
		// wantPlan 显式要方案不被否决穿透，留痕只放只读收尾分支。
		if judgeBlocksAutoExec(judgeRep, recSource) {
			report.Summary = strings.TrimSpace(report.Summary) +
				"；【合议否决】执行建议来源报告未被采信，未自动进入方案（理由见 verdicts）"
			report.NeedsFollowup = append(report.NeedsFollowup, "合议否决执行建议，补采核实后再议（见 verdicts 否决理由）")
		}
		applyDisputeCap(&report, judgeRep, recSource)
		return &report, nil
	}
	plan, err := s.planAndApprove(ctx, sess, input, chain)
	if err != nil {
		return nil, err
	}
	// 终局组装与 faultChain 对齐（2026-09-15 终审修复）：合议报告为体（裁决/校准置信度
	// 进终报），建议经 mergeJudge 只从 plan 透传；链聚合证据/足迹前序合并。
	final := mergeJudge(judgeRep, plan)
	final.Evidence = append(append([]protocol.Evidence{}, report.Evidence...), final.Evidence...)
	final.ExecutedSteps = append(append(protocol.StringList{}, report.ExecutedSteps...), final.ExecutedSteps...)
	applyDisputeCap(final, judgeRep, recSource)
	return final, nil
}

// trimPatrolDomains 巡检域裁剪：输入命中哪些专家的症状词就只巡哪些域；
// 无命中（真全身体检）或全域命中 → 原样全量。symptoms 允许泛词，作裁剪判据正合适；
// 路由层已保证进巡检的输入不含强域意图（强域词在更高优先级直派专家），这里兜的是
// LLM 语义面把单域查询误判进巡检的场景。
func trimPatrolDomains(tbl *agents.RoutingTable, input string, domains []fanoutChild) []fanoutChild {
	lower := strings.ToLower(input)
	var hit []fanoutChild
	for _, c := range domains {
		if tbl.SymptomsHit(c.slug, lower) {
			hit = append(hit, c)
		}
	}
	if len(hit) == 0 || len(hit) == len(domains) {
		return domains
	}
	return hit
}

// filterDisabled 插拔闸门 3（扇出构建）：被禁成员直接剔除，返回跳过清单供报告标注
// （巡检 5 域禁 2 域跑 3 域；spec §4）。
func (s *Scheduler) filterDisabled(children []fanoutChild) ([]fanoutChild, []string) {
	var kept []fanoutChild
	var skipped []string
	for _, c := range children {
		if !s.d().Plug.Enabled(c.slug) {
			skipped = append(skipped, c.slug)
			continue
		}
		kept = append(kept, c)
	}
	return kept, skipped
}
