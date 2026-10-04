package scheduler

import (
	"errors"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
)

var errFake = errors.New("x")

func rep(agent, conf string, action string) protocol.Report {
	r := protocol.Report{AgentName: agent, Conclusion: "结论", Confidence: conf}
	if action != "" {
		r.Recommendation = &protocol.Rec{Action: action, RequiresApproval: true}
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
	}
	for _, c := range cases {
		got, hit := judgeReason(c.in)
		if got != c.want || hit != c.hit {
			t.Fatalf("%s: want (%s,%v) got (%s,%v)", c.name, c.want, c.hit, got, hit)
		}
	}
}

func TestJudgeReasonExcludesPlaceholder(t *testing.T) {
	degraded := degradedReport("specialists/memory-analysis", errFake)
	valid := validReports([]protocol.Report{degraded, rep("a", protocol.ConfidenceHigh, "")})
	if len(valid) != 1 {
		t.Fatalf("占位报告必须被排除: %+v", valid)
	}
	if _, hit := judgeReason(valid); hit {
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
	out := clipForJudge([]protocol.Report{rep("b", protocol.ConfidenceHigh, ""), big}, 8)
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
	delta := applyCalibration(judge, valid)
	if judge.Confidence != protocol.ConfidenceMedium || !strings.Contains(judge.Summary, "钳制") {
		t.Fatalf("超限上调必须钳到 medium+注记: %s %s", judge.Confidence, judge.Summary)
	}
	if delta != 1 {
		t.Fatalf("delta 应为 +1: %d", delta)
	}
	// 多数派 high 逼宫：低值报告无诚实信号 → 上调被回退。
	noSignal := rep("low-agent", protocol.ConfidenceLow, "")
	judge2 := &protocol.Report{Confidence: protocol.ConfidenceMedium,
		Verdicts: protocol.Verdicts{{Agent: "low-agent", Stance: protocol.VerdictAdopt}}}
	if d := applyCalibration(judge2, []protocol.Report{noSignal, highRep}); judge2.Confidence != protocol.ConfidenceLow || d != 0 {
		t.Fatalf("无诚实信号依据的上调必须回退: %s d=%d", judge2.Confidence, d)
	}
}

func TestApplyDisputeCap(t *testing.T) {
	judge := &protocol.Report{Verdicts: protocol.Verdicts{
		{Agent: "specialists/io-analysis", Stance: protocol.VerdictDispute}}}
	final := &protocol.Report{Confidence: protocol.ConfidenceHigh}
	applyDisputeCap(final, judge, "specialists/io-analysis")
	if final.Confidence != protocol.ConfidenceMedium {
		t.Fatalf("dispute 来源必须钳 ≤ medium: %s", final.Confidence)
	}
	final2 := &protocol.Report{Confidence: protocol.ConfidenceHigh}
	applyDisputeCap(final2, judge, "other-agent")
	if final2.Confidence != protocol.ConfidenceHigh {
		t.Fatal("非 dispute 来源不得钳制")
	}
}

func TestStanceAndGate(t *testing.T) {
	judge := &protocol.Report{Verdicts: protocol.Verdicts{
		{Agent: "specialists/io-analysis", Stance: protocol.VerdictReject, Reason: "与证据冲突"},
		{Agent: "specialists/memory-analysis", Stance: protocol.VerdictDispute}}}
	if !judgeBlocksAutoExec(judge, "specialists/io-analysis") {
		t.Fatal("reject 来源必须阻塞自动执行")
	}
	if judgeBlocksAutoExec(judge, "specialists/memory-analysis") {
		t.Fatal("dispute 不得阻塞")
	}
	if judgeBlocksAutoExec(nil, "x") || stanceOn(nil, "x") != "" {
		t.Fatal("judge=nil 必须 fail-open（不阻塞、无 stance）")
	}
}

func TestMergeJudge(t *testing.T) {
	orig := &protocol.Report{AgentName: "workflow/fault-diagnosis", Symptom: "检测对象：h。",
		Conclusion: "拼接结论", Evidence: []protocol.Evidence{{Tool: "t"}}, ExecutedSteps: protocol.StringList{"workflow/a"}}
	judge := &protocol.Report{AgentName: JudgeSlug, Conclusion: "综合定论", Confidence: protocol.ConfidenceMedium,
		Evidence: []protocol.Evidence{{Tool: "j"}}}
	got := mergeJudge(judge, orig)
	if got.AgentName != JudgeSlug || got.Conclusion != "综合定论" || got.Symptom != "检测对象：h。" {
		t.Fatalf("结论/置信度以合议为准、symptom 透传: %+v", got)
	}
	if len(got.Evidence) != 2 || len(got.ExecutedSteps) != 1 {
		t.Fatalf("evidence/executed_steps 须合并: %+v", got)
	}
	if mergeJudge(nil, orig) == orig {
		t.Fatal("judge=nil 应返回拷贝而非原指针")
	}
}

// TestMergeJudgeRecommendationOwnership C1 终审修复：合议无执行权限（spec §1/§3.4）——
// 建议字段只来自 orig，合议报告里自产的 recommendation 一律视为越权输出丢弃。
func TestMergeJudgeRecommendationOwnership(t *testing.T) {
	judgeRec := &protocol.Rec{Action: protocol.ActionTune}
	origRec := &protocol.Rec{Action: protocol.ActionKillAndRestart, RequiresApproval: true, RequiresExecution: true}

	// ① 合议带建议 + orig 无 → out 无建议（越权输出不得直达最终报告）。
	got := mergeJudge(&protocol.Report{Confidence: protocol.ConfidenceLow, Recommendation: judgeRec, RequestType: "restart"},
		&protocol.Report{Confidence: protocol.ConfidenceLow})
	if got.Recommendation != nil || got.RequestType != "" {
		t.Fatalf("合议自产建议必须被剥离: %+v", got.Recommendation)
	}
	// ② 合议带建议 + orig 带 → orig 的胜（执行侧建议不被合议覆盖）。
	got = mergeJudge(&protocol.Report{Recommendation: judgeRec, RequestType: "tune"},
		&protocol.Report{Recommendation: origRec, RequestType: "restart", Rollback: "回退方案", RollbackSteps: protocol.StringList{"workflow/rollback"}})
	if got.Recommendation == nil || got.Recommendation.Action != protocol.ActionKillAndRestart {
		t.Fatalf("orig 建议必须胜出: %+v", got.Recommendation)
	}
	if got.RequestType != "restart" || got.Rollback != "回退方案" || len(got.RollbackSteps) != 1 {
		t.Fatalf("request_type/rollback 照旧从 orig 拷: rt=%s rb=%s rbs=%v", got.RequestType, got.Rollback, got.RollbackSteps)
	}
	// ③ 合议无建议 + orig 带 → orig 的胜（原有透传语义保持）。
	got = mergeJudge(&protocol.Report{}, &protocol.Report{Recommendation: origRec, RequestType: "restart"})
	if got.Recommendation == nil || got.Recommendation.Action != protocol.ActionKillAndRestart || got.RequestType != "restart" {
		t.Fatalf("orig 建议透传不得回归: %+v rt=%s", got.Recommendation, got.RequestType)
	}
	// judge=nil fail-open：orig 建议原样保留。
	if cp := mergeJudge(nil, &protocol.Report{Recommendation: origRec}); cp.Recommendation != origRec {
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
	out := mergeJudge(judge, orig)
	if len(out.Charts) != 2 || out.Charts[0].Title != "磁盘用量分布" || out.Charts[1].Type != "topo" {
		t.Fatalf("charts 应 orig+judge 去重合并: %+v", out.Charts)
	}
	// judge 为 nil：原样返回 orig（charts 保留）。
	out2 := mergeJudge(nil, orig)
	if len(out2.Charts) != 1 {
		t.Fatalf("judge=nil 应原样透传: %+v", out2.Charts)
	}
}

// 批次一百二十七：结构化接力指令与 evidence 同款合并语义——orig 在前合议在后，
// annotateJudgeVeto 写在合并后的存活报告上不受本合并影响。
func TestMergeJudgeFollowupsPassthrough(t *testing.T) {
	orig := &protocol.Report{Followups: []protocol.Followup{{By: "specialists/a", What: "子报告待办"}}}
	judge := &protocol.Report{Followups: []protocol.Followup{{By: JudgeSlug, What: "合议待办"}}}
	out := mergeJudge(judge, orig)
	if len(out.Followups) != 2 || out.Followups[0].By != "specialists/a" || out.Followups[1].By != JudgeSlug {
		t.Fatalf("followups 应 orig+judge 合并: %+v", out.Followups)
	}
	if cp := mergeJudge(nil, orig); len(cp.Followups) != 1 {
		t.Fatalf("judge=nil 应浅拷保留: %+v", cp.Followups)
	}
}
