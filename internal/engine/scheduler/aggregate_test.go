package scheduler

import (
	"fmt"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
)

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
