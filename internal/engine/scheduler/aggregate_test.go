package scheduler

import (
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
