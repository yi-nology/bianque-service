package metrics

import (
	"testing"

	dto "github.com/prometheus/client_model/go"

	ekitmetrics "git.enjoye.top/enjoydream/ekit/observability/metrics"
)

// TestPreseedMCPTool 预播种语义：调用后 /metrics 可见（client_golang Vec 首样本前
// 不输出——播种的意义所在）；幂等（重复播种不翻倍）；histogram 零观测输出 count=0
// 而非引入 0s 样本。
func TestPreseedMCPTool(t *testing.T) {
	PreseedMCPTool("seed-srv", "seed_tool")
	PreseedMCPTool("seed-srv", "seed_tool") // 幂等

	fams, err := ekitmetrics.Registry.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	var calls, latency int
	for _, f := range fams {
		switch f.GetName() {
		case "bianque_mcp_tool_calls_total":
			for _, m := range f.GetMetric() {
				if label(m, "server") == "seed-srv" && label(m, "tool") == "seed_tool" {
					calls++
					if label(m, "outcome") != "ok" {
						t.Fatalf("应只播 outcome=ok，得 %s", label(m, "outcome"))
					}
					if m.GetCounter().GetValue() != 0 {
						t.Fatalf("播种应为 0 值，得 %v", m.GetCounter().GetValue())
					}
				}
			}
		case "bianque_mcp_tool_latency_seconds":
			for _, m := range f.GetMetric() {
				if label(m, "server") == "seed-srv" && label(m, "tool") == "seed_tool" {
					latency++
					if m.GetHistogram().GetSampleCount() != 0 {
						t.Fatalf("histogram 播种不应引入观测样本，count=%d", m.GetHistogram().GetSampleCount())
					}
				}
			}
		}
	}
	if calls != 1 {
		t.Fatalf("calls 应恰 1 条序列（幂等不翻倍），得 %d", calls)
	}
	if latency != 1 {
		t.Fatalf("latency 应恰 1 条序列，得 %d", latency)
	}
}

func label(m *dto.Metric, k string) string {
	for _, l := range m.GetLabel() {
		if l.GetName() == k {
			return l.GetValue()
		}
	}
	return ""
}
