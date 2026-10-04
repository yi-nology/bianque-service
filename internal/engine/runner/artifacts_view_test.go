package runner

// 批次一百二十七：上游产物注入视图（分级摘要+预算降级）单测。
// 语义锚点：注入面是「结论+干了啥+待跟进+证据摘要」，证据全文不进下游 prompt；
// 预算超限从最旧报告起降级单行（近的保全量）；followups 结构化优先回退旧字符串。

import (
	"encoding/json"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
)

func digestReports(n int) []protocol.Report {
	out := make([]protocol.Report, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, protocol.Report{
			AgentName: "specialists/domain-" + string(rune('a'+i)), Domain: "d",
			Confidence: protocol.ConfidenceMedium,
			Conclusion: "结论文本",
			Summary:    "摘要文本",
			ExecutedSteps: protocol.StringList{
				"specialists/domain-" + string(rune('a'+i)), "specialists/collect"},
			Evidence: []protocol.Evidence{
				{Tool: "t1", Snippet: "snippet-1"},
				{Tool: "t2", Snippet: "snippet-2"},
				{Tool: "t3", Snippet: "snippet-3"},
			},
		})
	}
	return out
}

func TestRenderArtifactsDigestBasic(t *testing.T) {
	reps := digestReports(2)
	// Symptom=检测对象行+跨轮历史通道（symptomLine(host, flowInput)），必须渲染。
	reps[0].Symptom = "检测对象：h。<system-reminder source=\"conversation_history\">\n【历史对话】\n用户：内存OOM"
	got := renderArtifactsDigest(reps, 0)
	for _, want := range []string{
		"共 2 份", "上游[1]", "上游[2]", "specialists/domain-a", "置信度=medium",
		"检测对象与上下文：检测对象：h。", "【历史对话】", "内存OOM",
		"结论：结论文本", "干了啥：specialists/domain-a、specialists/collect（2 步）",
		"证据：3 条", "[t1] snippet-1", "其余 1 条在会话环节台账",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("摘要视图缺 %q:\n%s", want, got)
		}
	}
	// 证据全文只保留首 N 条 snippet，第三条不进注入面。
	if strings.Contains(got, "snippet-3") {
		t.Fatalf("第 3 条证据不应进注入视图:\n%s", got)
	}
}

func TestRenderArtifactsDigestMeta(t *testing.T) {
	reps := digestReports(1)
	reps[0].Meta = &protocol.StepMeta{DurationMS: 1500, ToolCalls: 3, Iterations: 2}
	got := renderArtifactsDigest(reps, 0)
	if !strings.Contains(got, "耗时=1500ms") || !strings.Contains(got, "工具=3") || !strings.Contains(got, "轮次=2") {
		t.Fatalf("meta 信封未呈现:\n%s", got)
	}
}

func TestRenderArtifactsDigestBudgetDegrade(t *testing.T) {
	reps := digestReports(4)
	// 预算=全量的 85%：最旧（序号小）的先降级为单行，尾部报告保留完整块。
	full := renderArtifactsDigest(reps, 0)
	got := renderArtifactsDigest(reps, len(full)*85/100)
	if !strings.Contains(got, "### 上游[1] specialists/domain-a · 置信度=medium · 结论：") {
		t.Fatalf("最旧报告应降级为单行:\n%s", got)
	}
	if !strings.Contains(got, "### 上游[4] specialists/domain-d · 域=d · 置信度=medium") {
		t.Fatalf("最新报告应保留完整块:\n%s", got)
	}
	if len(got) > len(full) {
		t.Fatalf("降级后应短于全量: got=%d full=%d", len(got), len(full))
	}
}

func TestRenderArtifactsDigestExtremeBudget(t *testing.T) {
	reps := digestReports(3)
	got := renderArtifactsDigest(reps, 64) // 连单个单行都放不下：整体 rune 截断收尾
	if !strings.Contains(got, "已按预算截断") {
		t.Fatalf("极端预算应有截断标注:\n%s", got)
	}
	// 截断按 rune 计（byte 切分会切碎 UTF-8），预算+省略号即上限（rune 口径）。
	const tail = "\n…（已按预算截断）"
	if rs := []rune(strings.TrimSuffix(got, tail)); len(rs) > 65 { // 64 截断位 + 省略号
		t.Fatalf("截断应保 64+省略号 rune 内: got=%d rune", len(rs))
	}
}

func TestRenderArtifactsDigestFollowupsDualSource(t *testing.T) {
	reps := digestReports(1)
	// 结构化优先：needs_followup 不双显。
	reps[0].Followups = []protocol.Followup{{By: "workflow/verdict-judge", What: "补采核实", Why: "否决"}}
	reps[0].NeedsFollowup = protocol.StringList{"旧字符串"}
	got := renderArtifactsDigest(reps, 0)
	if !strings.Contains(got, "待跟进：workflow/verdict-judge: 补采核实（否决）") || strings.Contains(got, "旧字符串") {
		t.Fatalf("结构化 followups 应优先且不双显:\n%s", got)
	}
	// 无结构化：回退旧字符串。
	reps[0].Followups = nil
	got = renderArtifactsDigest(reps, 0)
	if !strings.Contains(got, "待跟进：旧字符串") {
		t.Fatalf("无结构化应回退 needs_followup:\n%s", got)
	}
}

func TestRenderArtifactsDigestEmpty(t *testing.T) {
	if got := renderArtifactsDigest(nil, 0); got != "" {
		t.Fatalf("空报告集应返回空串: %q", got)
	}
}

func TestArtifactsBudgetOrDefault(t *testing.T) {
	r := &Runner{}
	if got := r.artifactsBudgetOrDefault(); got != DefaultArtifactsBudget {
		t.Fatalf("未配置应缺省 120KB: %d", got)
	}
	r.artifactsBudget = 4096
	if got := r.artifactsBudgetOrDefault(); got != 4096 {
		t.Fatalf("正数应直通: %d", got)
	}
	r.artifactsBudget = -1
	if got := r.artifactsBudgetOrDefault(); got != 0 {
		t.Fatalf("负数应表达不限(0): %d", got)
	}
}

// TestArtifactsReportJSONRoundTrip followups/meta 随报告 JSON 落库往返（LLM 输出不含
// 这两字段——omitempty 保证未回填/未接力时不落键，mock 断言零漂移）。
func TestArtifactsReportJSONRoundTrip(t *testing.T) {
	raw, err := json.Marshal(protocol.Report{AgentName: "specialists/a", Confidence: protocol.ConfidenceHigh})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "followups") || strings.Contains(string(raw), "meta") {
		t.Fatalf("空 followups/meta 不应落键: %s", raw)
	}
	full, err := json.Marshal(protocol.Report{
		Followups: []protocol.Followup{{By: "chain/x", What: "重跑", Why: "闸门驳回"}},
		Meta:      &protocol.StepMeta{DurationMS: 900, ToolCalls: 2, Iterations: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	var back protocol.Report
	if err := json.Unmarshal(full, &back); err != nil {
		t.Fatal(err)
	}
	if len(back.Followups) != 1 || back.Followups[0].By != "chain/x" || back.Meta == nil || back.Meta.DurationMS != 900 {
		t.Fatalf("followups/meta 往返失真: %+v", back)
	}
}
