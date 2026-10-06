// GenAI 语义约定指标测试（批次一百八十八 R6a）：三面计数/直方图按模型维度落键，
// cached 单列；空模型名回退 unknown（外部看板不出现空 label 值）。
package metrics

import (
	"testing"

	dto "github.com/prometheus/client_model/go"

	ekitmetrics "git.enjoye.top/enjoydream/ekit/observability/metrics"
)

func findFam(t *testing.T, name string) *dto.MetricFamily {
	t.Helper()
	fams, err := ekitmetrics.Registry.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	for _, f := range fams {
		if f.GetName() == name {
			return f
		}
	}
	t.Fatalf("指标 %s 未注册", name)
	return nil
}

func TestObserveGenAIUsage(t *testing.T) {
	ObserveGenAIUsage("qwen-max", 100, 20, 50, 1.5)
	ObserveGenAIUsage("qwen-max", 0, 0, 30, 0.5)

	tok := findFam(t, "gen_ai_client_token_usage_total")
	sums := map[string]float64{}
	for _, m := range tok.GetMetric() {
		var model, typ string
		for _, l := range m.GetLabel() {
			switch l.GetName() {
			case "gen_ai_request_model":
				model = l.GetValue()
			case "gen_ai_token_type":
				typ = l.GetValue()
			}
		}
		if model == "qwen-max" {
			sums[typ] = m.GetCounter().GetValue()
		}
	}
	if sums["input"] != 100 || sums["cached"] != 20 || sums["output"] != 80 {
		t.Fatalf("token 计数不符: %v", sums)
	}

	ops := findFam(t, "gen_ai_client_operation_total")
	var calls float64
	for _, m := range ops.GetMetric() {
		for _, l := range m.GetLabel() { // label 序=名字典序，禁按下标取
			if l.GetName() == "gen_ai_request_model" && l.GetValue() == "qwen-max" {
				calls += m.GetCounter().GetValue()
			}
		}
	}
	if calls != 2 {
		t.Fatalf("调用计数应=2: %v", calls)
	}

	dur := findFam(t, "gen_ai_client_operation_duration_seconds")
	var count uint64
	for _, m := range dur.GetMetric() {
		for _, l := range m.GetLabel() {
			if l.GetName() == "gen_ai_request_model" && l.GetValue() == "qwen-max" {
				count = m.GetHistogram().GetSampleCount()
			}
		}
	}
	if count != 2 {
		t.Fatalf("直方图观测数应=2: %d", count)
	}
}

func TestObserveGenAIUsageUnknownModel(t *testing.T) {
	ObserveGenAIUsage("", 1, 0, 1, 0.1)
	tok := findFam(t, "gen_ai_client_token_usage_total")
	for _, m := range tok.GetMetric() {
		for _, l := range m.GetLabel() {
			if l.GetName() == "gen_ai_request_model" && l.GetValue() == "" {
				t.Fatal("空模型名未回退 unknown")
			}
		}
	}
}

func TestObserveEvalAuto(t *testing.T) {
	ObserveEvalAuto("started")
	findFam(t, "bianque_eval_auto_total") // 注册即可见
}
