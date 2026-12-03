package metrics

// 会话状态迁移计数（批次五百四十四）的行为判定。
//
// 两个面必须能被面板看见，否则「挂起期迁移写丢失」这件事在运维面上完全隐形：
//   - session_status_write_failures_total：迁移写**失败**（DB 故障）——此前这些写点
//     丢弃返回值，写不进去与「他方已处理」无声不可分辨；
//   - session_stalled_wait_converged_total：从滞留等待审批态收敛到终态——正常路径恒 0，
//     非零=有会话曾经搁浅（靠终态收敛的修复路径救回）。
//
// 本包零内部依赖（架构策略：metrics 只认外部指标库）⇒ 状态字面量在此写死，
// 与 model 包的常量同值但**不 import**（避免把纯指标面拖出内依赖）。

import (
	"testing"

	dto "github.com/prometheus/client_model/go"

	ekitmetrics "github.com/oekit/metrics"
)

func findSessionStatusFam(t *testing.T, name string) *dto.MetricFamily {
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

// counterValue 取某指标族里指定 label 组合的计数值（label 序=名字典序，禁按下标取）。
func counterValue(t *testing.T, fam *dto.MetricFamily, labels map[string]string) float64 {
	t.Helper()
	for _, m := range fam.GetMetric() {
		got := map[string]string{}
		for _, l := range m.GetLabel() {
			got[l.GetName()] = l.GetValue()
		}
		match := true
		for k, v := range labels {
			if got[k] != v {
				match = false
				break
			}
		}
		if match {
			return m.GetCounter().GetValue()
		}
	}
	return 0
}

func TestObserveSessionStatusWriteFailure(t *testing.T) {
	name := "bianque_session_status_write_failures_total"
	before := counterValue(t, findSessionStatusFam(t, name), map[string]string{"from": "running", "to": "waiting_approval"})
	ObserveSessionStatusWriteFailure("running", "waiting_approval")
	after := counterValue(t, findSessionStatusFam(t, name), map[string]string{"from": "running", "to": "waiting_approval"})
	if after != before+1 {
		t.Fatalf("迁移写失败计数应自增 1: before=%v after=%v", before, after)
	}
}

func TestObserveSessionStalledWaitConverged(t *testing.T) {
	name := "bianque_session_stalled_wait_converged_total"
	before := counterValue(t, findSessionStatusFam(t, name), map[string]string{"to": "succeeded"})
	ObserveSessionStalledWaitConverged("succeeded")
	after := counterValue(t, findSessionStatusFam(t, name), map[string]string{"to": "succeeded"})
	if after != before+1 {
		t.Fatalf("滞留收敛计数应自增 1: before=%v after=%v", before, after)
	}
}
