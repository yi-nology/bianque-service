// Package report 报告合并面：把多份专家报告合成一份（编排面三簇共用——
// 编排流、通用顾问、结论合议各要合并自己的子报告）。
//
// 为什么独立成包而不是塞进 contract：contract 是**跨簇契约**（类型与窄接口，
// 纯声明面，不放实现）；报告合并是**共享实现**（三簇调同一段算法）。
// 放 contract 会破「contract 不放实现」这条规矩；复制到各簇则是三份实现漂移。
//
// 依赖面：只认 agent-harness 的 protocol（报告结构）——零内部依赖，leaf。
package report

import (
	"fmt"
	"sort"
	"strings"

	"github.com/oagentkit/textx/reportutil"
	"github.com/yi-nology/agent-harness/protocol"
)

// RecStepsKey 建议标的的规范化指纹（步集排序拼接）：同型建议的步集全同视为同一标的
// 共识；有异即视为潜在互斥交合议裁决——宁可多裁（fail-open 安全），不可漏裁。
//
// 下沉到本包的理由：报告合并（聚合）要用它做去重，而它原定义在裁决簇（judge.go）——
// 那是「共享实现依赖上层」，方向反了。词汇归词汇包，裁决簇反过来引用它。
func RecStepsKey(rec protocol.Rec) string {
	steps := append([]string{}, rec.Steps.Std()...)
	sort.Strings(steps)
	return strings.Join(steps, "\n")
}

// StubMark 占位报告标记（该域专家为占位 stub）。
const StubMark = "该域专家为占位 stub"

// DegradedMark 失败/未确认标记（子环节调用失败时的结论前缀）。
//
// 下沉到本包的理由：降级占位报告（DegradedReport）与失败标记是一对词汇，
// 且降级占位报告要读这个标记——两者同在报告域才不产生「共享实现依赖上层」。
const DegradedMark = "该域 agent 失败/未确认"

// DegradedReport 子环节失败的低置信占位（失败兜底：标注"该域 agent 失败/未确认"，不编造结论）。
func DegradedReport(defName string, err error) protocol.Report {
	return protocol.Report{
		AgentName:  defName,
		Domain:     "未知",
		Symptom:    "检测对象：未知。该域 agent 调用失败/未确认。",
		Conclusion: fmt.Sprintf("%s：%v", DegradedMark, err),
		Evidence: []protocol.Evidence{{
			Tool:           "runner",
			Snippet:        fmt.Sprintf("degraded err=%v", err),
			Interpretation: "失败兜底占位报告，不阻塞其余域聚合",
		}},
		Recommendation: &protocol.Rec{Action: protocol.ActionNone},
		Confidence:     protocol.ConfidenceLow,
		Summary:        "该域 agent 失败/未确认，已按失败兜底标注",
		Scope:          "in",
	}
}

// Aggregate N→1 聚合（PHASE1_PLAN §4.4/AGENTS 报告协议）：
// evidence 透传合并下游条目（保留 snippet 原样、不二次提炼）；charts 同语义透传
// （去重+上限）；confidence 取最低；executed_steps 汇总；severity 取最高（只升不降，
// 批次一百三十七）；impact_scopes 去重合并；证据编号缺省补挂（合成报告兜底）。
// 第二返回值为执行建议来源 slug（第一个 action != none && requires_approval 的子报告 AgentName；无则空串）。
func Aggregate(parentSlug string, reports []protocol.Report) (protocol.Report, string) {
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
	var recSource, carriedKey string
	rank := map[string]int{protocol.ConfidenceHigh: 3, protocol.ConfidenceMedium: 2, protocol.ConfidenceLow: 1}

	for _, r := range reports {
		// 证据编号逐子报告补挂（批次一百三十七）：LLM 报告已在 ParseReport 挂号原样
		// 保留；合成报告（stub/降级占位）缺号时以子报告 slug 为前缀补挂——编号指回
		// 来源专家，裁决引用才可回溯。r 是循环副本，改写不外溢。
		protocol.AssignEvidenceIDs(&r)
		// evidence 透传（不二次提炼）。
		agg.Evidence = append(agg.Evidence, r.Evidence...)
		// 结构化接力指令透传（批次一百二十七）：与 needs_followup 字符串同口径合并。
		agg.Followups = append(agg.Followups, r.Followups...)
		// charts 可视化附件透传（visualization 跟着证据走，改写=篡改采集数据）。
		agg.Charts = MergeCharts(agg.Charts, r.Charts)
		// executed_steps 汇总（含子 agent 自身 slug）。
		agg.ExecutedSteps = append(agg.ExecutedSteps, r.ExecutedSteps...)
		// 严重度只升不降（批次一百三十七）：子报告未评估（空）不拉低聚合面。
		agg.Severity = protocol.MaxSeverity(agg.Severity, r.Severity)
		// 受影响对象清单透传去重（批次一百三十七）。
		agg.ImpactScopes = MergeStringListDedup(agg.ImpactScopes, r.ImpactScopes)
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
			agg.Risk = JoinNonEmpty(agg.Risk, r.Risk, "；")
		}
		if rank[r.Confidence] < rank[agg.Confidence] {
			agg.Confidence = r.Confidence
		}
		// 取第一个可执行建议（单建议载体，批次一百三十二 Phase② 收账）：协议/审批面/
		// 执行链按单建议设计，多建议合并不改载体——未入聚合的建议由 preserveDroppedRecs
		// 写结构化接力指令保全，不静默丢失。
		if agg.Recommendation == nil && r.Recommendation != nil &&
			r.Recommendation.Action != protocol.ActionNone && r.Recommendation.RequiresApproval {
			cp := *r.Recommendation
			agg.Recommendation = &cp
			agg.RequestType = r.RequestType
			agg.Rollback = r.Rollback
			agg.RollbackSteps = r.RollbackSteps
			recSource = r.AgentName // 合议否决判据的追踪目标（spec §4）
			carriedKey = RecStepsKey(cp)
		}
	}
	PreserveDroppedRecs(&agg, reports, recSource, carriedKey)
	// 证据编号兜底（批次一百三十七）：逐子报告补挂后理论无缺号，这里防未来旁路路径
	//（直接塞 agg.Evidence 的新代码）——已挂号的条目原样保留，编号全程稳定。
	protocol.AssignEvidenceIDs(&agg)
	agg.Conclusion = strings.Join(conclusions, "；")
	agg.Impact = strings.Join(impacts, "；")
	agg.Summary = strings.Join(summaries, "；")
	return agg, recSource
}

// mergeStringListDedup 清单字段保序去重合并（impact_scopes 聚合语义：透传不改写条目）。
func MergeStringListDedup(base, extra protocol.StringList) protocol.StringList {
	if len(extra) == 0 {
		return base
	}
	seen := make(map[string]bool, len(base)+len(extra))
	for _, s := range base {
		seen[s] = true
	}
	out := base
	for _, s := range extra {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// preserveDroppedRecs 未入聚合载体的执行建议保全（批次一百三十二 Phase②）：聚合按
// 单建议设计，此前未入选建议被静默丢弃——合议选边（批次一百二十八）缓解了「选错」
// 的面，但被丢弃建议对方案环节/终报读者不可见仍是信息缺口。与被采纳建议步集异源
// （recStepsKey 异）的执行建议逐份写 Followup+needs_followup 双写（批次一百二十七
// 双写纪律），注入视图/合议/方案环节/终报跟进栏均可见；步集同源=同标的共识，不写
// （防噪音）。recSource 为空（无可执行建议被聚合采纳）不写。
func PreserveDroppedRecs(agg *protocol.Report, reports []protocol.Report, recSource, carriedKey string) {
	if recSource == "" || carriedKey == "" {
		return
	}
	for _, r := range reports {
		if r.AgentName == recSource {
			continue
		}
		rec := r.Recommendation
		if rec == nil || rec.Action == "" || rec.Action == protocol.ActionNone || !rec.RequiresApproval {
			continue
		}
		if RecStepsKey(*rec) == carriedKey {
			continue // 同标的共识
		}
		what := fmt.Sprintf("执行建议未入聚合载体（action=%s，%d 步）", rec.Action, len(rec.Steps.Std()))
		agg.Followups = append(agg.Followups, protocol.Followup{
			By:   r.AgentName,
			What: what,
			Why:  fmt.Sprintf("聚合单执行建议（来源 %s）；保留待合议/人工裁决", recSource),
		})
		agg.NeedsFollowup = append(agg.NeedsFollowup, fmt.Sprintf("[%s] %s", r.AgentName, what))
	}
}

func JoinNonEmpty(a, b, sep string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return a + sep + b
}

// mergeCharts 可视化附件透传合并：Type+Title 去重（无标题不判重）、总量上限防刷屏。
// charts 是锦上添花的展示字段——聚合/合议只做忠实承载，绝不改写子报告的图数据。
func MergeCharts(base []protocol.ChartSpec, extra ...[]protocol.ChartSpec) []protocol.ChartSpec {
	const chartCap = 8
	out := base
	seen := make(map[string]bool, len(base))
	for _, c := range base {
		if c.Title != "" {
			seen[c.Type+"|"+c.Title] = true
		}
	}
	for _, src := range extra {
		for _, c := range src {
			if len(out) >= chartCap {
				return out
			}
			if c.Title != "" {
				key := c.Type + "|" + c.Title
				if seen[key] {
					continue
				}
				seen[key] = true
			}
			out = append(out, c)
		}
	}
	return out
}

// StubReport 占位专家固定报告（kind=stub，验证派发与协议往返；Phase② 替换真实实现）。
func StubReport(defName, domain string) protocol.Report {
	return protocol.Report{
		AgentName:  defName,
		Domain:     domain,
		Symptom:    "检测对象：未知。占位专家（stub）——本域诊断能力 Phase② 上线。",
		Conclusion: StubMark + "，未产出真实结论",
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

// RiskLevel 按 request_type 的风险分档（1-4，§4.2 治理闸门）。
// LLM 评估只升不降——Phase① 引擎侧给基准档，审批服务叠加上游评估后取 max。
func RiskLevel(plan *protocol.Report) int {
	switch plan.RequestType {
	case "delete", "format", "fsck", "upgrade", "shrink", "wipe":
		return 4
	case "package_install", "array_volume":
		return 3
	case "kill", "restart", "tune":
		return 2
	default:
		return 1
	}
}

// RiskFromText LLM 风险评估文本 → 等级（只升不降策略中的 llm 侧值）。
//
// 与 RiskLevel 同域（都是「报告 → 风险档」的纯推导），故同在报告包。
// 词表单源 = oagentkit/textx/reportutil（批次四百八十二收编）：外部审查专家常用
// 别名（P0/fatal/blocker/严重/高危…）折叠进 high——旧版只认 critical/high/medium
// 三词，LLM 写「P0」会**静默落最低档**喂审批闸（只升不降救不回引擎侧同低的情况，
// 高危意见触发不了高风险裁决）。本仓 4 档顶格 critical 保留特判（上游词表把
// critical 折进 high）；越界词仍落最低档（与旧版一致，引擎基线/编目档在外层兜底）。
func RiskFromText(s string) int {
	if strings.EqualFold(strings.TrimSpace(s), "critical") {
		return 4
	}
	norm, _ := reportutil.Normalize(s)
	return reportutil.Rank(norm)
}
