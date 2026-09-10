package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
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

	children, _ := s.filterDisabled([]fanoutChild{
		{"specialists/memory-analysis", input},
		{"specialists/io-analysis", input},
		{"specialists/network-analysis", input},
		{"platform/ask-ops", "采集与问题相关的性能快照、日志与进程事实：" + input},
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

	diagReport := Aggregate("workflow/fault-diagnosis", results)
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

	// ④ 方案环节判据 = 用户意图（wantPlan）或诊断给出可执行建议；只读分诊直接汇总。
	// （diagReport 自 ③ 起未再变化，hasExec 判据沿用。）
	if !wantPlan && !hasExec {
		return &diagReport, nil
	}
	plan, err := s.planAndApprove(ctx, sess, input, chain)
	if err != nil {
		return nil, err
	}
	// ⑤ 汇总：以方案为中心，附诊断证据。
	final := *plan
	final.Evidence = append(append([]protocol.Evidence{}, diagReport.Evidence...), plan.Evidence...)
	final.ExecutedSteps = append(diagReport.ExecutedSteps, plan.ExecutedSteps...)
	return &final, nil
}

// patrolFlow 巡检编排（P1 第二入口）：并行多域只读采集 → 异常项聚合。
func (s *Scheduler) patrolFlow(ctx context.Context, sess *model.Session, input string) (*protocol.Report, error) {
	patrolStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		Seq: 1, AgentSlug: "workflow/system-patrol", StepType: "readonly", Depth: 1, Status: "created"}
	if err := repo.CreateStep(ctx, s.d().DB, patrolStep); err != nil {
		return nil, fmt.Errorf("创建巡检环节失败: %w", err)
	}
	patrolID := patrolStep.ID
	_, _ = repo.TransitionStep(ctx, s.d().DB, patrolID, "created", "running")

	domains := []fanoutChild{
		{"specialists/security-assistant", "安全基线巡检：security-switch/SELinux/审计/认证/SSH 配置"},
		{"specialists/memory-analysis", "内存维度巡检"},
		{"specialists/io-analysis", "IO 与存储维度巡检"},
		{"specialists/network-analysis", "网络维度巡检"},
	}
	// 巡检域裁剪：单域问题不值得全身体检（实弹复盘 2026-09-09：LLM 把"负载曲线"判进
	// 巡检入口，5 域全量 248k tok 换一份相关报告）。词表 = agents.yaml symptoms，无硬编码。
	children := append([]fanoutChild{{"platform/ask-ops", "巡检采集：性能快照、系统清单、日志设施状态。巡检诉求：" + input}},
		trimPatrolDomains(s.d().Reg.Routing(), input, domains)...)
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

	report := Aggregate("workflow/system-patrol", results)
	report.Symptom = "检测对象：" + sess.Host + "。" + input
	report.Domain = "巡检"
	if len(patrolSkipped) > 0 {
		report.Summary += "（已停用跳过：" + strings.Join(patrolSkipped, "、") + "）"
	}
	if raw, err := json.Marshal(report); err == nil {
		_ = repo.SetStepReport(ctx, s.d().DB, patrolID, raw)
	}
	_, _ = repo.TransitionStep(ctx, s.d().DB, patrolID, "running", "succeeded")
	s.pubStepFinished(sess.SessionID, sess.CaseID, patrolID, "workflow/system-patrol", "succeeded")
	s.pub(sess.SessionID, sess.CaseID, &patrolID, eventbus.EventReportValidated, "info",
		map[string]any{"confidence": report.Confidence, "anomalies": len(report.Evidence)})
	return &report, nil
}

// runPackChain 包声明诊断链（编排链数据化 v1）：线性只读步骤 + 聚合报告；
// wantPlan 或聚合建议执行时自动衔接平台治理闭环（planAndApprove：方案→风险评估→
// 审批→执行→验证——治理环节不归包管）。失败/被禁步骤降级占位不阻塞（bottom gate
// 已建行留痕），与扇出 degraded 同语义。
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
		map[string]any{"agent": ch.Slug, "steps": len(ch.Steps)})

	var chain []protocol.Report
	for i, st := range ch.Steps {
		instruction := strings.ReplaceAll(st.Instruction, "{{input}}", input)
		_, rep, err := s.runAgentStep(ctx, sess, &topID, i+1, ch.Slug, st.Agent, "readonly", instruction, 2, chain)
		if err != nil || rep == nil {
			chain = append(chain, degradedReport(st.Agent, fmt.Errorf("步骤失败: %v", err)))
			continue
		}
		chain = append(chain, *rep)
	}

	report := Aggregate(ch.Slug, chain)
	report.Symptom = "检测对象：" + sess.Host + "。" + input
	if raw, err := json.Marshal(report); err == nil {
		_ = repo.SetStepReport(ctx, s.d().DB, topID, raw)
	}
	_, _ = repo.TransitionStep(ctx, s.d().DB, topID, "running", "succeeded")
	s.pubStepFinished(sess.SessionID, sess.CaseID, topID, ch.Slug, "succeeded")
	s.pub(sess.SessionID, sess.CaseID, &topID, eventbus.EventReportValidated, "info",
		map[string]any{"confidence": report.Confidence, "evidence": len(report.Evidence)})

	hasExec := report.Recommendation != nil && report.Recommendation.Action != protocol.ActionNone
	if !wantPlan && !hasExec {
		return &report, nil
	}
	plan, err := s.planAndApprove(ctx, sess, input, chain)
	if err != nil {
		return nil, err
	}
	final := *plan
	final.Evidence = append(append([]protocol.Evidence{}, report.Evidence...), plan.Evidence...)
	final.ExecutedSteps = append(report.ExecutedSteps, plan.ExecutedSteps...)
	return &final, nil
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
