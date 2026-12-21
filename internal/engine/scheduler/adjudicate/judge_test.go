package adjudicate

import (
	"errors"
	rpt "git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/report"
	"os"
	"strings"
	"testing"

	"github.com/yi-nology/goagent-kernel/protocol"
)

var errFake = errors.New("x")

func rep(agent, conf string, action string) protocol.Report {
	r := protocol.Report{AgentName: agent, Conclusion: "结论", Confidence: conf}
	if action != "" {
		r.Recommendation = &protocol.Rec{Action: action, RequiresApproval: true}
	}
	return r
}

func repSteps(agent, conf, action string, steps ...string) protocol.Report {
	r := rep(agent, conf, action)
	if r.Recommendation != nil {
		r.Recommendation.Steps = protocol.StringList(steps)
	}
	return r
}

func TestJudgeReasonTruthTable(t *testing.T) {
	cases := []struct {
		name, want string
		hit        bool
		in         []protocol.Report
	}{
		{"单源", "single_source", false, []protocol.Report{rep("a", protocol.ConfidenceHigh, "")}},
		{"无分歧", "no_conflict_signal", false, []protocol.Report{rep("a", protocol.ConfidenceHigh, ""), rep("b", protocol.ConfidenceHigh, "")}},
		{"低置信触发", "low_confidence", true, []protocol.Report{rep("a", protocol.ConfidenceMedium, ""), rep("b", protocol.ConfidenceLow, "")}},
		{"跨度两级触发", "confidence_split", true, []protocol.Report{rep("a", protocol.ConfidenceHigh, ""), rep("b", protocol.ConfidenceLow, "")}},
		{"建议互斥触发", "action_conflict", true, []protocol.Report{
			rep("a", protocol.ConfidenceHigh, protocol.ActionKillAndRestart),
			rep("b", protocol.ConfidenceHigh, protocol.ActionTune)}},
		// 批次一百二十九：同型异标窄门——action 枚举同型但步集（标的）有异=潜在互斥，
		// 交合议语义仲裁；步集全同=同一标的共识，不裁。
		{"同型异标触发", "semantic_conflict", true, []protocol.Report{
			repSteps("a", protocol.ConfidenceHigh, protocol.ActionKillAndRestart, "systemctl restart nginx"),
			repSteps("b", protocol.ConfidenceHigh, protocol.ActionKillAndRestart, "kill -9 1234")}},
		{"同型同标缺省档细分", "actionable_no_conflict", false, []protocol.Report{
			repSteps("a", protocol.ConfidenceHigh, protocol.ActionKillAndRestart, "systemctl restart nginx"),
			repSteps("b", protocol.ConfidenceHigh, protocol.ActionKillAndRestart, "systemctl restart nginx")}},
		{"同型异标无步集触发", "semantic_conflict", true, []protocol.Report{
			repSteps("a", protocol.ConfidenceHigh, protocol.ActionTune, "sysctl -w vm.swappiness=10"),
			rep("b", protocol.ConfidenceHigh, protocol.ActionTune)}},
		// 批次一百三十：同域「处置 vs 明确无恙」窄门——同域两份对同一对象的相反判定
		// 是确定性矛盾；跨域 benign+actionable 是正常互补（内存无恙+CPU 异常可同真）。
		{"同域处置vs无恙触发", "benign_conflict", true, func() []protocol.Report {
			a := repSteps("a", protocol.ConfidenceHigh, protocol.ActionKillAndRestart, "kill -9 1234")
			a.Domain = "内存"
			b := rep("b", protocol.ConfidenceHigh, "")
			b.Domain = "内存"
			b.Conclusion = "内存维度未见异常"
			return []protocol.Report{a, b}
		}()},
		{"跨域处置vs无恙不触发", "actionable_no_conflict", false, func() []protocol.Report {
			a := repSteps("a", protocol.ConfidenceHigh, protocol.ActionKillAndRestart, "kill -9 1234")
			a.Domain = "CPU"
			b := rep("b", protocol.ConfidenceHigh, "")
			b.Domain = "内存"
			b.Conclusion = "内存维度未见异常"
			return []protocol.Report{a, b}
		}()},
		{"域缺省不判同域", "actionable_no_conflict", false, func() []protocol.Report {
			a := repSteps("a", protocol.ConfidenceHigh, protocol.ActionKillAndRestart, "kill -9 1234")
			b := rep("b", protocol.ConfidenceHigh, "")
			b.Conclusion = "该域未见异常"
			return []protocol.Report{a, b}
		}()},
		{"无恙词面无建议集不触发", "no_conflict_signal", false, func() []protocol.Report {
			a := rep("a", protocol.ConfidenceHigh, "")
			a.Conclusion = "未见异常"
			b := rep("b", protocol.ConfidenceHigh, "")
			b.Conclusion = "一切正常"
			return []protocol.Report{a, b}
		}()},
	}
	for _, c := range cases {
		got, hit := JudgeReason(c.in)
		if got != c.want || hit != c.hit {
			t.Fatalf("%s: want (%s,%v) got (%s,%v)", c.name, c.want, c.hit, got, hit)
		}
	}
}

func TestJudgeReasonExcludesPlaceholder(t *testing.T) {
	degraded := rpt.DegradedReport("specialists/memory-analysis", errFake)
	valid := ValidReports([]protocol.Report{degraded, rep("a", protocol.ConfidenceHigh, "")})
	if len(valid) != 1 {
		t.Fatalf("占位报告必须被排除: %+v", valid)
	}
	if _, hit := JudgeReason(valid); hit {
		t.Fatal("仅剩单有效源不应触发")
	}
}

func TestClipForJudge(t *testing.T) {
	big := protocol.Report{AgentName: "a", Conclusion: "c", Confidence: protocol.ConfidenceLow}
	for i := 0; i < 10; i++ {
		big.Evidence = append(big.Evidence, protocol.Evidence{Tool: "t"})
	}
	for i := 0; i < 12; i++ {
		big.ExecutedSteps = append(big.ExecutedSteps, "workflow/x")
	}
	out := ClipForJudge([]protocol.Report{rep("b", protocol.ConfidenceHigh, ""), big}, 8)
	if len(out) != 2 {
		t.Fatalf("报告数应保留: %d", len(out))
	}
	var clipped protocol.Report
	for _, r := range out {
		if r.AgentName == "a" {
			clipped = r
		}
	}
	if len(clipped.Evidence) != 6 || len(clipped.ExecutedSteps) != 8 {
		t.Fatalf("裁剪边界错误: ev=%d steps=%d", len(clipped.Evidence), len(clipped.ExecutedSteps))
	}
}

func TestApplyCalibrationClampAndBasis(t *testing.T) {
	// 基线=adopt 最低=low；claimed=high（超限 2 级）→ 钳到 medium 并留注记。
	lowRep := rep("low-agent", protocol.ConfidenceLow, "")
	lowRep.Summary = "该域采集证据不足，无法定论"
	highRep := rep("high-agent", protocol.ConfidenceHigh, "")
	valid := []protocol.Report{lowRep, highRep}
	judge := &protocol.Report{Confidence: protocol.ConfidenceHigh,
		Verdicts: protocol.Verdicts{
			{Agent: "low-agent", Stance: protocol.VerdictAdopt},
			{Agent: "high-agent", Stance: protocol.VerdictAdopt}}}
	delta, clamp := ApplyCalibration(judge, valid)
	if judge.Confidence != protocol.ConfidenceMedium || !strings.Contains(judge.Summary, "钳制") {
		t.Fatalf("超限上调必须钳到 medium+注记: %s %s", judge.Confidence, judge.Summary)
	}
	if delta != 1 {
		t.Fatalf("delta 应为 +1: %d", delta)
	}
	if clamp != "clamped_over" {
		t.Fatalf("钳制原因应留痕 clamped_over: %q", clamp)
	}
	// 多数派 high 逼宫：低值报告无诚实信号 → 上调被回退。
	noSignal := rep("low-agent", protocol.ConfidenceLow, "")
	judge2 := &protocol.Report{Confidence: protocol.ConfidenceMedium,
		Verdicts: protocol.Verdicts{{Agent: "low-agent", Stance: protocol.VerdictAdopt}}}
	if d, c := ApplyCalibration(judge2, []protocol.Report{noSignal, highRep}); judge2.Confidence != protocol.ConfidenceLow || d != 0 || c != "clamped_no_signal" {
		t.Fatalf("无诚实信号依据的上调必须回退: %s d=%d clamp=%q", judge2.Confidence, d, c)
	}
	// 未钳制路径：clamp 为空串（verdict_judged 事件 calibration 字段省略语义）。
	judge3 := &protocol.Report{Confidence: protocol.ConfidenceLow,
		Verdicts: protocol.Verdicts{{Agent: "low-agent", Stance: protocol.VerdictAdopt}}}
	if _, c := ApplyCalibration(judge3, []protocol.Report{rep("low-agent", protocol.ConfidenceLow, "")}); c != "" {
		t.Fatalf("未钳制时 clamp 应为空: %q", c)
	}
}

func TestApplyDisputeCap(t *testing.T) {
	judge := &protocol.Report{Verdicts: protocol.Verdicts{
		{Agent: "specialists/io-analysis", Stance: protocol.VerdictDispute}}}
	final := &protocol.Report{Confidence: protocol.ConfidenceHigh}
	ApplyDisputeCap(final, judge, "specialists/io-analysis")
	if final.Confidence != protocol.ConfidenceMedium {
		t.Fatalf("dispute 来源必须钳 ≤ medium: %s", final.Confidence)
	}
	final2 := &protocol.Report{Confidence: protocol.ConfidenceHigh}
	ApplyDisputeCap(final2, judge, "other-agent")
	if final2.Confidence != protocol.ConfidenceHigh {
		t.Fatal("非 dispute 来源不得钳制")
	}
}

func TestStanceAndGate(t *testing.T) {
	judge := &protocol.Report{Verdicts: protocol.Verdicts{
		{Agent: "specialists/io-analysis", Stance: protocol.VerdictReject, Reason: "与证据冲突"},
		{Agent: "specialists/memory-analysis", Stance: protocol.VerdictDispute}}}
	if !JudgeBlocksAutoExec(judge, "specialists/io-analysis") {
		t.Fatal("reject 来源必须阻塞自动执行")
	}
	if JudgeBlocksAutoExec(judge, "specialists/memory-analysis") {
		t.Fatal("dispute 不得阻塞")
	}
	if JudgeBlocksAutoExec(nil, "x") || StanceOn(nil, "x") != "" {
		t.Fatal("judge=nil 必须 fail-open（不阻塞、无 stance）")
	}
}

func TestMergeJudge(t *testing.T) {
	orig := &protocol.Report{AgentName: "workflow/fault-diagnosis", Symptom: "检测对象：h。",
		Conclusion: "拼接结论", Evidence: []protocol.Evidence{{Tool: "t"}}, ExecutedSteps: protocol.StringList{"workflow/a"}}
	judge := &protocol.Report{AgentName: JudgeSlug, Conclusion: "综合定论", Confidence: protocol.ConfidenceMedium,
		Evidence: []protocol.Evidence{{Tool: "j"}}}
	got := MergeJudge(judge, orig)
	if got.AgentName != JudgeSlug || got.Conclusion != "综合定论" || got.Symptom != "检测对象：h。" {
		t.Fatalf("结论/置信度以合议为准、symptom 透传: %+v", got)
	}
	if len(got.Evidence) != 2 || len(got.ExecutedSteps) != 1 {
		t.Fatalf("evidence/executed_steps 须合并: %+v", got)
	}
	if MergeJudge(nil, orig) == orig {
		t.Fatal("judge=nil 应返回拷贝而非原指针")
	}
}

// TestMergeJudgeRecommendationOwnership C1 终审修复：合议无执行权限（spec §1/§3.4）——
// 建议字段只来自 orig，合议报告里自产的 recommendation 一律视为越权输出丢弃。
func TestMergeJudgeRecommendationOwnership(t *testing.T) {
	judgeRec := &protocol.Rec{Action: protocol.ActionTune}
	origRec := &protocol.Rec{Action: protocol.ActionKillAndRestart, RequiresApproval: true, RequiresExecution: true}

	// ① 合议带建议 + orig 无 → out 无建议（越权输出不得直达最终报告）。
	got := MergeJudge(&protocol.Report{Confidence: protocol.ConfidenceLow, Recommendation: judgeRec, RequestType: "restart"},
		&protocol.Report{Confidence: protocol.ConfidenceLow})
	if got.Recommendation != nil || got.RequestType != "" {
		t.Fatalf("合议自产建议必须被剥离: %+v", got.Recommendation)
	}
	// ② 合议带建议 + orig 带 → orig 的胜（执行侧建议不被合议覆盖）。
	got = MergeJudge(&protocol.Report{Recommendation: judgeRec, RequestType: "tune"},
		&protocol.Report{Recommendation: origRec, RequestType: "restart", Rollback: "回退方案", RollbackSteps: protocol.StringList{"workflow/rollback"}})
	if got.Recommendation == nil || got.Recommendation.Action != protocol.ActionKillAndRestart {
		t.Fatalf("orig 建议必须胜出: %+v", got.Recommendation)
	}
	if got.RequestType != "restart" || got.Rollback != "回退方案" || len(got.RollbackSteps) != 1 {
		t.Fatalf("request_type/rollback 照旧从 orig 拷: rt=%s rb=%s rbs=%v", got.RequestType, got.Rollback, got.RollbackSteps)
	}
	// ③ 合议无建议 + orig 带 → orig 的胜（原有透传语义保持）。
	got = MergeJudge(&protocol.Report{}, &protocol.Report{Recommendation: origRec, RequestType: "restart"})
	if got.Recommendation == nil || got.Recommendation.Action != protocol.ActionKillAndRestart || got.RequestType != "restart" {
		t.Fatalf("orig 建议透传不得回归: %+v rt=%s", got.Recommendation, got.RequestType)
	}
	// judge=nil fail-open：orig 建议原样保留。
	if cp := MergeJudge(nil, &protocol.Report{Recommendation: origRec}); cp.Recommendation != origRec {
		t.Fatalf("judge=nil 浅拷贝应保留 orig 建议: %+v", cp.Recommendation)
	}
}

// T-merge-charts 合议合并不吃掉子专家画的图：orig 在前、合议在后、同名去重。
func TestMergeJudgeChartsPassthrough(t *testing.T) {
	orig := &protocol.Report{AgentName: "specialists/io-analysis", Charts: []protocol.ChartSpec{
		{Type: "pie", Title: "磁盘用量分布"},
	}}
	judge := &protocol.Report{AgentName: "workflow/verdict-judge", Charts: []protocol.ChartSpec{
		{Type: "pie", Title: "磁盘用量分布"},  // 同名：去重
		{Type: "topo", Title: "故障传播路径"}, // 异名：保留
	}}
	out := MergeJudge(judge, orig)
	if len(out.Charts) != 2 || out.Charts[0].Title != "磁盘用量分布" || out.Charts[1].Type != "topo" {
		t.Fatalf("charts 应 orig+judge 去重合并: %+v", out.Charts)
	}
	// judge 为 nil：原样返回 orig（charts 保留）。
	out2 := MergeJudge(nil, orig)
	if len(out2.Charts) != 1 {
		t.Fatalf("judge=nil 应原样透传: %+v", out2.Charts)
	}
}

// 批次一百二十七：结构化接力指令与 evidence 同款合并语义——orig 在前合议在后，
// annotateJudgeVeto 写在合并后的存活报告上不受本合并影响。
func TestMergeJudgeFollowupsPassthrough(t *testing.T) {
	orig := &protocol.Report{Followups: []protocol.Followup{{By: "specialists/a", What: "子报告待办"}}}
	judge := &protocol.Report{Followups: []protocol.Followup{{By: JudgeSlug, What: "合议待办"}}}
	out := MergeJudge(judge, orig)
	if len(out.Followups) != 2 || out.Followups[0].By != "specialists/a" || out.Followups[1].By != JudgeSlug {
		t.Fatalf("followups 应 orig+judge 合并: %+v", out.Followups)
	}
	if cp := MergeJudge(nil, orig); len(cp.Followups) != 1 {
		t.Fatalf("judge=nil 应浅拷保留: %+v", cp.Followups)
	}
}

// 批次一百二十八：裁剪丢弃必须显式告知（「全部专家报告」声称与静默缺份的矛盾）。
func TestJudgeInstructionClipNote(t *testing.T) {
	reps := []protocol.Report{rep("a", protocol.ConfidenceHigh, ""), rep("b", protocol.ConfidenceHigh, "")}
	full := JudgeInstruction("诉求", reps, 2)
	if strings.Contains(full, "未纳入") {
		t.Fatalf("无裁剪不得出现丢弃注记: %s", full)
	}
	if !strings.HasPrefix(full, "【结论合议】") {
		t.Fatal("【结论合议】嗅探标记不得改动")
	}
	clipped := JudgeInstruction("诉求", reps[:1], 2)
	if !strings.Contains(clipped, "另有 1 份报告未纳入") || !strings.Contains(clipped, "仅限下发的 1 份") {
		t.Fatalf("裁剪丢弃数必须显式告知: %s", clipped)
	}
}

// 批次一百二十八：verdicts 覆盖校验——漏裁可检出，补记条目带引擎来源标注。
func TestUncoveredSlugs(t *testing.T) {
	valid := []protocol.Report{rep("a", protocol.ConfidenceHigh, ""), rep("b", protocol.ConfidenceMedium, ""), rep("c", protocol.ConfidenceLow, "")}
	if got := UncoveredSlugs(valid, protocol.Verdicts{{Agent: "a", Stance: protocol.VerdictAdopt}}); len(got) != 2 || got[0] != "b" || got[1] != "c" {
		t.Fatalf("漏裁报告应全数检出: %v", got)
	}
	if got := UncoveredSlugs(valid, protocol.Verdicts{{Agent: "a", Stance: protocol.VerdictAdopt}, {Agent: "b", Stance: protocol.VerdictDispute}, {Agent: "c", Stance: protocol.VerdictReject}}); len(got) != 0 {
		t.Fatalf("全覆盖应零漏裁: %v", got)
	}
}

// 2026-12-21 43 实弹 sess-1221-ffbve94j：judge 把 verdicts[].agent 写成
// 「KylinInsight 分析专家（上游[1]）」⇒ 逐字比对全 miss，5 份全被引擎补记 dispute
// （coverage_gap），实际被 adopt 的报告也打成存疑。归一匹配后覆盖/姿态/基线都应命中。
func TestVerdictAgentDecorationTolerance(t *testing.T) {
	valid := []protocol.Report{
		rep("KylinInsight 分析专家", protocol.ConfidenceMedium, ""),
		rep("KylinInsight 查询与证据专家", protocol.ConfidenceLow, ""),
	}
	verdicts := protocol.Verdicts{
		{Agent: "KylinInsight 分析专家（上游[1]）", Stance: protocol.VerdictAdopt},
		{Agent: "上游[2] KylinInsight 查询与证据专家", Stance: protocol.VerdictAdopt},
	}
	if got := UncoveredSlugs(valid, verdicts); len(got) != 0 {
		t.Fatalf("带注记的 verdicts 不应判漏裁: %v", got)
	}
	judge := &protocol.Report{Verdicts: verdicts}
	if got := StanceOn(judge, "KylinInsight 分析专家"); got != protocol.VerdictAdopt {
		t.Fatalf("StanceOn 应命中带注记裁决: %q", got)
	}
	if got := AdoptMin(valid, verdicts); got != protocol.ConfidenceLow {
		t.Fatalf("AdoptMin 应纳入带注记 adopt（取最低低置信）: %q", got)
	}
	// 精确匹配优先：原件与注记并存取原件。
	mixed := protocol.Verdicts{
		{Agent: "KylinInsight 分析专家", Stance: protocol.VerdictDispute},
		{Agent: "KylinInsight 分析专家（上游[1]）", Stance: protocol.VerdictAdopt},
	}
	if got := StanceOn(&protocol.Report{Verdicts: mixed}, "KylinInsight 分析专家"); got != protocol.VerdictDispute {
		t.Fatalf("精确匹配应优先于归一匹配: %q", got)
	}
	// 真漏裁不受影响。
	if got := UncoveredSlugs(valid, protocol.Verdicts{{Agent: "KylinInsight 分析专家（上游[1]）", Stance: protocol.VerdictAdopt}}); len(got) != 1 || got[0] != "KylinInsight 查询与证据专家" {
		t.Fatalf("真漏裁应仍检出: %v", got)
	}
	if got := verdictAgentKey(" 上游[3] 某专家（上游[3]/说明） "); got != "某专家" {
		t.Fatalf("归一键应剥前缀与多层尾注: %q", got)
	}
}

// 批次一百二十八：裁决选边候选判定——仅 dispute+唯一被采信带建议者可选；reject 不选边
// （阻塞牙齿不被中和）；多份被采信=裁决不自洽，保守不选。
func TestJudgeEndorsedSlug(t *testing.T) {
	recReports := []protocol.Report{
		rep("a", protocol.ConfidenceHigh, protocol.ActionTune),             // recSource（被存疑）
		rep("b", protocol.ConfidenceMedium, protocol.ActionKillAndRestart), // 被采信候选
		rep("c", protocol.ConfidenceHigh, ""),                              // 无建议
	}
	disputeJudge := &protocol.Report{Verdicts: protocol.Verdicts{
		{Agent: "a", Stance: protocol.VerdictDispute}, {Agent: "b", Stance: protocol.VerdictAdopt}, {Agent: "c", Stance: protocol.VerdictAdopt}}}
	if got := JudgeEndorsedSlug(disputeJudge, recReports, "a"); got != "b" {
		t.Fatalf("dispute 来源+唯一带建议被采信者应选边: %q", got)
	}
	rejectJudge := &protocol.Report{Verdicts: protocol.Verdicts{
		{Agent: "a", Stance: protocol.VerdictReject}, {Agent: "b", Stance: protocol.VerdictAdopt}}}
	if got := JudgeEndorsedSlug(rejectJudge, recReports, "a"); got != "" {
		t.Fatalf("reject 来源不得选边（阻塞牙齿不被中和）: %q", got)
	}
	// 两份被采信带建议报告并存=裁决不自洽，保守不选。
	twoAdoptRecs := append(append([]protocol.Report{}, recReports...), rep("d", protocol.ConfidenceHigh, protocol.ActionTune))
	twoJudge := &protocol.Report{Verdicts: protocol.Verdicts{
		{Agent: "a", Stance: protocol.VerdictDispute}, {Agent: "b", Stance: protocol.VerdictAdopt}, {Agent: "d", Stance: protocol.VerdictAdopt}}}
	if got := JudgeEndorsedSlug(twoJudge, twoAdoptRecs, "a"); got != "" {
		t.Fatalf("两份被采信建议并存不得选边: %q", got)
	}
	// 被采信方无执行建议：不构成选边候选。
	noRecJudge := &protocol.Report{Verdicts: protocol.Verdicts{
		{Agent: "a", Stance: protocol.VerdictDispute}, {Agent: "c", Stance: protocol.VerdictAdopt}}}
	if got := JudgeEndorsedSlug(noRecJudge, recReports, "a"); got != "" {
		t.Fatalf("被采信方无建议不得选边: %q", got)
	}
	// 合议自身永不入候选（批次一百三十一防御补口）：合议越权自产建议+verdicts 对自身
	// adopt 时，不得经选边回流终报（「合议无执行权」铁律不做概率假设）。
	selfRec := &protocol.Report{AgentName: JudgeSlug, Conclusion: "结论", Confidence: protocol.ConfidenceHigh,
		Recommendation: &protocol.Rec{Action: protocol.ActionKillAndRestart, RequiresApproval: true}}
	selfReports := append(append([]protocol.Report{}, recReports...), *selfRec)
	selfJudge := &protocol.Report{Verdicts: protocol.Verdicts{
		{Agent: "a", Stance: protocol.VerdictDispute}, {Agent: JudgeSlug, Stance: protocol.VerdictAdopt}}}
	if got := JudgeEndorsedSlug(selfJudge, selfReports, "a"); got != "" {
		t.Fatalf("合议自身不得成为选边候选: %q", got)
	}
	if got := JudgeEndorsedSlug(disputeJudge, recReports, ""); got != "" {
		t.Fatalf("recSource 为空（无执行建议链路）不得选边: %q", got)
	}
	if got := JudgeEndorsedSlug(nil, recReports, "a"); got != "" {
		t.Fatalf("judge=nil fail-open 不得选边: %q", got)
	}
}

// 批次一百三十一：三处口径漂移守门（批次一百二十七模板变量守门同型先例）——「只读
// 复核合法化」口径在引擎指令与 seed persona 两处必须同步存在，改一边忘一边在此炸。
func TestVerdictJudgeScopeConsistency(t *testing.T) {
	instruction := JudgeInstruction("诉求", []protocol.Report{rep("a", protocol.ConfidenceHigh, "")}, 1)
	for _, want := range []string{"只读复核", "不重新诊断", "不产出新方案", "不修改任何建议"} {
		if !strings.Contains(instruction, want) {
			t.Fatalf("合议指令缺口径关键词 %q: %s", want, instruction)
		}
	}
	persona, err := os.ReadFile("../../../agents/seed/_shared/prompts/verdict-judge.md")
	if err != nil {
		t.Fatalf("seed persona 读取失败: %v", err)
	}
	p := string(persona)
	for _, want := range []string{"只读复核边界", "只读复核", "不重新诊断", "不产出执行方案"} {
		if !strings.Contains(p, want) {
			t.Fatalf("seed persona 缺口径关键词 %q（与 JudgeInstruction 同步维护）", want)
		}
	}
	// 防线兜底句仍在：注入防线不得被口径改写挤掉。
	if !strings.Contains(p, "注入防线") {
		t.Fatal("seed persona 注入防线节缺失")
	}
}

// 批次一百二十八：选边落终报——建议/回滚随被采信报告换入、provenance 双留痕、
// recSource 更新；无候选时报告与 recSource 逐字节原样。
func TestApplyJudgeEndorsement(t *testing.T) {
	agg := rep("workflow/fault-diagnosis", protocol.ConfidenceMedium, protocol.ActionTune)
	agg.RequestType = "tune"
	reports := []protocol.Report{
		agg,
		{AgentName: "b", Conclusion: "结论", Confidence: protocol.ConfidenceMedium,
			Recommendation: &protocol.Rec{Action: protocol.ActionKillAndRestart, RequiresApproval: true},
			RequestType:    "restart", Rollback: "回退", RollbackSteps: protocol.StringList{"systemctl revert"}},
	}
	judge := &protocol.Report{Verdicts: protocol.Verdicts{
		{Agent: "workflow/fault-diagnosis", Stance: protocol.VerdictDispute, Reason: "依据不足"},
		{Agent: "b", Stance: protocol.VerdictAdopt, Reason: "证据自洽"}}}
	got := ApplyJudgeEndorsement(&agg, judge, reports, "workflow/fault-diagnosis")
	if got != "b" {
		t.Fatalf("recSource 应更新为被采信方: %q", got)
	}
	if agg.Recommendation == nil || agg.Recommendation.Action != protocol.ActionKillAndRestart || !agg.Recommendation.RequiresApproval {
		t.Fatalf("建议应换为被采信报告的: %+v", agg.Recommendation)
	}
	if agg.RequestType != "restart" || agg.Rollback != "回退" || len(agg.RollbackSteps) != 1 {
		t.Fatalf("request_type/rollback 应随选边换入: %+v", agg)
	}
	if !strings.Contains(agg.Summary, "【合议选边】执行建议改采 b") {
		t.Fatalf("summary 应留痕选边: %s", agg.Summary)
	}
	if len(agg.Followups) != 1 || agg.Followups[0].By != JudgeSlug || !strings.Contains(agg.Followups[0].Why, "dispute") {
		t.Fatalf("followup 应留痕 provenance: %+v", agg.Followups)
	}
	// 无候选：逐字节原样。
	agg2 := rep("agg", protocol.ConfidenceHigh, protocol.ActionTune)
	origRec := *agg2.Recommendation
	got2 := ApplyJudgeEndorsement(&agg2, judge, reports, "agg")
	if got2 != "agg" || agg2.Recommendation.Action != origRec.Action || len(agg2.Followups) != 0 {
		t.Fatalf("无候选应原样返回: %q %+v", got2, agg2)
	}
}

// 批次一百三十七：severity/impact_scopes 证据侧字段以 orig 为准——合议自报 severity 属
// 越权输出，与 recommendation 同语义剥离。
func TestMergeJudgeSeverityOwnership(t *testing.T) {
	orig := &protocol.Report{
		AgentName: "a", Confidence: protocol.ConfidenceHigh,
		Severity:     protocol.SeverityHigh,
		ImpactScopes: protocol.StringList{"svc-a"},
	}
	judge := &protocol.Report{
		AgentName: "workflow/verdict-judge", Confidence: protocol.ConfidenceHigh,
		Severity:     protocol.SeverityCritical,
		ImpactScopes: protocol.StringList{"judge-fabricated"},
	}
	out := MergeJudge(judge, orig)
	if out.Severity != protocol.SeverityHigh {
		t.Fatalf("severity 应以 orig 为准: %q", out.Severity)
	}
	if len(out.ImpactScopes) != 1 || out.ImpactScopes[0] != "svc-a" {
		t.Fatalf("impact_scopes 应以 orig 为准: %v", out.ImpactScopes)
	}
}

// 批次一百三十七：dispute 钳制同收 severity（≤medium）；未评估/adopt 不动。
func TestApplyDisputeCapSeverity(t *testing.T) {
	judge := &protocol.Report{AgentName: "workflow/verdict-judge",
		Verdicts: protocol.Verdicts{{Agent: "a", Stance: protocol.VerdictDispute}}}
	final := &protocol.Report{Confidence: protocol.ConfidenceHigh, Severity: protocol.SeverityCritical}
	ApplyDisputeCap(final, judge, "a")
	if final.Confidence != protocol.ConfidenceMedium || final.Severity != protocol.SeverityMedium {
		t.Fatalf("dispute 应双钳 ≤medium: conf=%s sev=%s", final.Confidence, final.Severity)
	}
	untouched := &protocol.Report{Confidence: protocol.ConfidenceLow, Severity: ""}
	ApplyDisputeCap(untouched, judge, "a")
	if untouched.Severity != "" || untouched.Confidence != protocol.ConfidenceLow {
		t.Fatalf("未评估/低值不得被拉: %+v", untouched)
	}
	adopt := &protocol.Report{AgentName: "workflow/verdict-judge",
		Verdicts: protocol.Verdicts{{Agent: "a", Stance: protocol.VerdictAdopt}}}
	kept := &protocol.Report{Confidence: protocol.ConfidenceHigh, Severity: protocol.SeverityHigh}
	ApplyDisputeCap(kept, adopt, "a")
	if kept.Severity != protocol.SeverityHigh {
		t.Fatalf("adopt 不钳: %q", kept.Severity)
	}
}

// 批次一百三十七：合议指令带证据引用契约；嗅探前缀【结论合议】不动。
func TestJudgeInstructionCitesEvidenceIDs(t *testing.T) {
	in := JudgeInstruction("磁盘满了", nil, 0)
	if !strings.HasPrefix(in, "【结论合议】") {
		t.Fatalf("mock 嗅探前缀不得变动: %q", in[:20])
	}
	for _, want := range []string{"evidence_ids", "宁缺勿造"} {
		if !strings.Contains(in, want) {
			t.Fatalf("指令缺证据引用契约 %q", want)
		}
	}
}

// r6 实弹组装语义根修：终局报告结论位保留诊断结论主体，处置/验证结论追加在后；
// 证据前序合并照旧（plan/verify 产物 = 处置验证报告或失败域兜底壳）。
func TestFinalizeWithPlanKeepsDiagnosisConclusion(t *testing.T) {
	base := &protocol.Report{AgentName: "workflow/fault-diagnosis", Domain: "故障诊断",
		Conclusion: "磁盘 92% 高水位+swap 97.8% 属实", Confidence: protocol.ConfidenceMedium,
		Evidence: []protocol.Evidence{{Tool: "df", Snippet: "92%"}}}
	verify := &protocol.Report{AgentName: "处置验证Agent", Domain: "验证",
		Conclusion: "处置验证通过：8 个步骤全部执行成功（exit=0）", Confidence: protocol.ConfidenceHigh,
		Evidence: []protocol.Evidence{{Tool: "verify", Snippet: "8/8"}}}
	final := FinalizeWithPlan(nil, verify, base, "")
	if !strings.Contains(final.Conclusion, "磁盘 92% 高水位") {
		t.Fatalf("终报结论应保留诊断结论主体，得 %q", final.Conclusion)
	}
	if !strings.Contains(final.Conclusion, "处置验证通过") {
		t.Fatalf("终报结论应包含处置/验证结论，得 %q", final.Conclusion)
	}
	if strings.Index(final.Conclusion, "磁盘 92%") > strings.Index(final.Conclusion, "处置验证通过") {
		t.Fatalf("诊断结论应排在处置结论之前，得 %q", final.Conclusion)
	}
	if len(final.Evidence) != 2 || final.Evidence[0].Tool != "df" {
		t.Fatalf("证据前序合并应保持（base 在前）：%+v", final.Evidence)
	}
	// 失败域壳形态（heal-plan 失败兜底）：诊断结论仍在，失败域说明如实附后。
	degraded := &protocol.Report{AgentName: "自愈方案Agent", Domain: "未知", Confidence: protocol.ConfidenceLow,
		Conclusion: rpt.DegradedMark + "：workflow/heal-plan: protocol: 输出不是统一报告 JSON"}
	final2 := FinalizeWithPlan(nil, degraded, base, "")
	if !strings.Contains(final2.Conclusion, "磁盘 92% 高水位") || !strings.Contains(final2.Conclusion, "失败/未确认") {
		t.Fatalf("失败域壳形态也应保诊断结论+失败说明，得 %q", final2.Conclusion)
	}
	// 去重与空安全。
	if got := joinConclusionKeepBody("", "x"); got != "x" {
		t.Fatalf("body 空应取 tail，得 %q", got)
	}
	if got := joinConclusionKeepBody("x", ""); got != "x" {
		t.Fatalf("tail 空应取 body，得 %q", got)
	}
	if got := joinConclusionKeepBody("x", "x；y"); got != "x；y" {
		t.Fatalf("tail 已含 body 不应重复拼，得 %q", got)
	}
}
