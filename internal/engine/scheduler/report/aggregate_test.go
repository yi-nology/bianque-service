package report

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yi-nology/goagent-kernel/protocol"
)

// TestRiskFromText 严重度词表（批次四百八十二收编 reportutil 单源后钉）：
// 规范词直取 + 外部审查专家别名折叠 + 越界词落最低档。
// ⭐ 别名用例（P0/Blocker/严重/fatal→3）在旧三词实现下**必红**（旧版静默落 1
// 喂审批闸——正是本批要修的缺陷形态）。
func TestRiskFromText(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{
		{"critical", 4},
		{"  CRITICAL ", 4},
		{"high", 3},
		{"medium", 2},
		{"low", 1},
		// 别名折叠（reportutil 词表）：旧三词实现全落 1。
		// ⭐ textx v0.8.0 四档化后（批四百八十七升级）：P0/fatal/blocker/致命/阻断
		// 提为 Critical=4（上游判断——这些词本应比 High 高，正是批 482 收编时被迫
		// critical 特判捞回顶格的那个语义）、p1/major/urgent=High=3、p2=Medium=2。
		{"P0", 4},
		{"Blocker", 4},
		{"fatal", 4},
		{"严重", 3},
		{"高危", 3},
		{"urgent", 3},
		{"P1", 3},
		{"major", 3},
		{"moderate", 2},
		{"warning", 2},
		{"中等", 2},
		{"p2", 2},
		{"p3", 1},
		{"nit", 1},
		{"提示", 1},
		// 越界：与旧版一致落最低档（外层只升不降兜底）
		{"", 1},
		{"未知词", 1},
	}
	for _, c := range cases {
		if got := RiskFromText(c.in); got != c.want {
			t.Errorf("RiskFromText(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestAggregateReturnsRecSource(t *testing.T) {
	reports := []protocol.Report{
		{AgentName: "specialists/memory-analysis", Confidence: protocol.ConfidenceHigh},
		{AgentName: "specialists/io-analysis", Confidence: protocol.ConfidenceLow,
			Recommendation: &protocol.Rec{Action: protocol.ActionTune, RequiresApproval: true}},
	}
	agg, source := Aggregate("workflow/fault-diagnosis", reports)
	if source != "specialists/io-analysis" {
		t.Fatalf("建议来源 slug 错误: %q", source)
	}
	if agg.Confidence != protocol.ConfidenceLow {
		t.Fatalf("取最低语义不得变: %s", agg.Confidence)
	}
	if _, source := Aggregate("x", reports[:1]); source != "" {
		t.Fatalf("无执行建议应返回空串: %q", source)
	}
}

// T-aggregate-charts 可视化附件透传：Type+Title 去重、无标题不判重、总量上限 8。
func TestAggregateChartsPassthrough(t *testing.T) {
	reports := []protocol.Report{
		{AgentName: "specialists/io-analysis", Charts: []protocol.ChartSpec{
			{Type: "pie", Title: "磁盘用量分布", Items: []protocol.ChartItem{{Label: "/", Value: 78}}},
			{Type: "topo", Title: "存储链路", Nodes: []protocol.ChartNode{{ID: "a", Label: "A"}}},
		}},
		{AgentName: "specialists/network-analysis", Charts: []protocol.ChartSpec{
			{Type: "pie", Title: "磁盘用量分布"},   // 同型同名：去重
			{Type: "line", Title: "eth0 流量"}, // 不同名：保留
			{Type: "pie"},                    // 无标题：不判重，保留
			{Type: "pie"},                    // 无标题第二张：同样保留
		}},
	}
	agg, _ := Aggregate("workflow/fault-diagnosis", reports)
	if len(agg.Charts) != 5 {
		t.Fatalf("去重后应 5 张图: %+v", agg.Charts)
	}
	if agg.Charts[0].Type != "pie" || agg.Charts[1].Type != "topo" || agg.Charts[2].Type != "line" {
		t.Fatalf("透传顺序应保持子报告序: %+v", agg.Charts)
	}
	// 上限 8：10 张只留前 8。
	many := []protocol.Report{{AgentName: "x"}}
	for i := 0; i < 10; i++ {
		many[0].Charts = append(many[0].Charts, protocol.ChartSpec{Type: "bar", Title: fmt.Sprintf("图 %d", i)})
	}
	agg2, _ := Aggregate("workflow/fault-diagnosis", many)
	if len(agg2.Charts) != 8 {
		t.Fatalf("应截断至 8 张: %d", len(agg2.Charts))
	}
}

// 批次一百二十七：结构化接力指令与 evidence 同口径透传合并（子报告 followups 不被聚合吃掉）。
func TestAggregateFollowupsPassthrough(t *testing.T) {
	reports := []protocol.Report{
		{AgentName: "specialists/a", Followups: []protocol.Followup{{By: "specialists/a", What: "扩容观察"}}},
		{AgentName: "specialists/b", Followups: []protocol.Followup{{By: "specialists/b", What: "补采集"}}},
	}
	agg, _ := Aggregate("workflow/fault-diagnosis", reports)
	if len(agg.Followups) != 2 || agg.Followups[0].What != "扩容观察" || agg.Followups[1].What != "补采集" {
		t.Fatalf("followups 应透传合并: %+v", agg.Followups)
	}
}

// 批次一百三十二 Phase②：未入聚合载体的执行建议保全——异标写 Followup+needs_followup
// 双写（By=建议来源、Why 记被采纳来源可溯源）；同标共识与单建议不写（防噪音）；
// 无建议被聚合采纳（recSource 空）不写。
func TestAggregateDroppedRecsPreserved(t *testing.T) {
	reports := []protocol.Report{
		{AgentName: "specialists/a", Confidence: protocol.ConfidenceHigh,
			Recommendation: &protocol.Rec{Action: protocol.ActionKillAndRestart, RequiresApproval: true,
				Steps: protocol.StringList{"systemctl restart nginx"}}},
		{AgentName: "specialists/b", Confidence: protocol.ConfidenceMedium,
			Recommendation: &protocol.Rec{Action: protocol.ActionTune, RequiresApproval: true,
				Steps: protocol.StringList{"sysctl -w vm.swappiness=10"}}},
		{AgentName: "specialists/c", Confidence: protocol.ConfidenceMedium}, // 无建议
	}
	agg, source := Aggregate("workflow/fault-diagnosis", reports)
	if source != "specialists/a" {
		t.Fatalf("首个建议来源不变: %q", source)
	}
	if len(agg.Followups) != 1 || agg.Followups[0].By != "specialists/b" ||
		!strings.Contains(agg.Followups[0].What, "action=tune") ||
		!strings.Contains(agg.Followups[0].Why, "来源 specialists/a") {
		t.Fatalf("异标未采纳建议应保全: %+v", agg.Followups)
	}
	if len(agg.NeedsFollowup) != 1 || !strings.Contains(agg.NeedsFollowup[0], "[specialists/b]") {
		t.Fatalf("needs_followup 应双写: %+v", agg.NeedsFollowup)
	}
	// 同标共识（步集同源）不写。
	same := []protocol.Report{
		{AgentName: "a", Confidence: protocol.ConfidenceHigh,
			Recommendation: &protocol.Rec{Action: protocol.ActionKillAndRestart, RequiresApproval: true,
				Steps: protocol.StringList{"systemctl restart nginx"}}},
		{AgentName: "b", Confidence: protocol.ConfidenceHigh,
			Recommendation: &protocol.Rec{Action: protocol.ActionKillAndRestart, RequiresApproval: true,
				Steps: protocol.StringList{"systemctl restart nginx"}}},
	}
	agg2, _ := Aggregate("workflow/fault-diagnosis", same)
	if len(agg2.Followups) != 0 || len(agg2.NeedsFollowup) != 0 {
		t.Fatalf("同标共识不应写保全: %+v %+v", agg2.Followups, agg2.NeedsFollowup)
	}
	// recSource 空（无 requires_approval 建议）不写。
	none := []protocol.Report{
		{AgentName: "a", Recommendation: &protocol.Rec{Action: protocol.ActionNone}},
		{AgentName: "b", Confidence: protocol.ConfidenceHigh,
			Recommendation: &protocol.Rec{Action: protocol.ActionTune, RequiresApproval: true}},
	}
	agg3, _ := Aggregate("workflow/fault-diagnosis", none)
	// a 无建议、b 建议被采纳（b=recSource）→ 无第三者，零保全。
	if len(agg3.Followups) != 0 || len(agg3.NeedsFollowup) != 0 {
		t.Fatalf("无第三者建议不应写保全: %+v", agg3.Followups)
	}
}

// 批次一百三十七：severity 聚合只升不降（取子报告最高；全空=未评估不臆造）。
func TestAggregateSeverityMax(t *testing.T) {
	reports := []protocol.Report{
		{AgentName: "a", Confidence: protocol.ConfidenceHigh, Severity: protocol.SeverityLow},
		{AgentName: "b", Confidence: protocol.ConfidenceHigh, Severity: protocol.SeverityCritical},
		{AgentName: "c", Confidence: protocol.ConfidenceHigh},
	}
	agg, _ := Aggregate("workflow/fault-diagnosis", reports)
	if agg.Severity != protocol.SeverityCritical {
		t.Fatalf("severity 应取最高: %q", agg.Severity)
	}
	agg2, _ := Aggregate("workflow/fault-diagnosis", reports[:1])
	_ = agg2
	none, _ := Aggregate("workflow/fault-diagnosis", []protocol.Report{{AgentName: "a", Confidence: protocol.ConfidenceHigh}})
	if none.Severity != "" {
		t.Fatalf("全未评估应保持空: %q", none.Severity)
	}
}

// 批次一百三十七：impact_scopes 保序去重合并。
func TestAggregateImpactScopesDedup(t *testing.T) {
	reports := []protocol.Report{
		{AgentName: "a", Confidence: protocol.ConfidenceHigh, ImpactScopes: []string{"svc-a", "pod-b"}},
		{AgentName: "b", Confidence: protocol.ConfidenceHigh, ImpactScopes: []string{"pod-b", "", "svc-c"}},
	}
	agg, _ := Aggregate("workflow/fault-diagnosis", reports)
	got := strings.Join(agg.ImpactScopes, ",")
	if got != "svc-a,pod-b,svc-c" {
		t.Fatalf("清单合并错误: %q", got)
	}
}

// 批次一百三十七：证据编号稳定性——子报告已挂号原样保留，合成缺号补挂。
func TestAggregateEvidenceIDStability(t *testing.T) {
	reports := []protocol.Report{
		{AgentName: "a", Confidence: protocol.ConfidenceHigh,
			Evidence: []protocol.Evidence{{Tool: "free", Interpretation: "i", ID: "a#E1"}}},
		{AgentName: "b", Confidence: protocol.ConfidenceHigh,
			Evidence: []protocol.Evidence{{Tool: "ps", Interpretation: "i2"}}},
	}
	agg, _ := Aggregate("workflow/fault-diagnosis", reports)
	if agg.Evidence[0].ID != "a#E1" {
		t.Fatalf("已挂号被改写: %q", agg.Evidence[0].ID)
	}
	if agg.Evidence[1].ID != "b#E1" {
		t.Fatalf("缺号未补挂: %q", agg.Evidence[1].ID)
	}
}
