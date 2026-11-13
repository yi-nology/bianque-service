package flow

// 扇出子协程 panic 收敛单测（内部包测试，跑在编排包内才能直调私有方法）：
// 零值依赖集的 RunAgentStep 在 Registry.Get 处必然 panic（nil 指针）——
// runFanoutChild 必须接住并产出 degradedReport。此前扇出协程无 recover，
// 子环节 panic 会杀死整个进程（所有在编会话含 waiting_approval 同时搁浅）。

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"

	"github.com/yi-nology/agent-harness/protocol"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestRunFanoutChildRecoversPanic(t *testing.T) {
	s := newFakeCore(&contract.Deps{}) // deps 零值：Reg 为 nil，RunAgentStep 内必然 panic
	rep := s.runFanoutChild(context.Background(),
		&model.Session{SessionID: "sess-fanout", CaseID: "case-fanout"},
		nil, 1, "workflow/system-patrol", "specialists/io-analysis", "readonly", "采集指令", 2)
	if rep == nil {
		t.Fatal("panic 应被就地收敛为 degraded 报告，不得外泄（外泄即进程崩溃）")
	}
	if rep.Confidence != protocol.ConfidenceLow {
		t.Fatalf("收敛报告应为低置信 degraded: %+v", rep)
	}
	if rep.AgentName != "specialists/io-analysis" {
		t.Fatalf("收敛报告应归属故障子域: %+v", rep.AgentName)
	}
}

// T-findings-chart 巡检确定性可视化：按域计数饼图、降序+同数标签字典序、slug 尾段标签、
// 空 findings 返回 nil（零异常不画图）。
func TestFindingsDomainChart(t *testing.T) {
	byDomain := map[string][]patrolFinding{
		"specialists/network-analysis": {{Group: "net"}, {Group: "net"}},
		"specialists/io-analysis":      {{Group: "io"}},
		"specialists/memory-analysis":  {{Group: "mem"}},
	}
	c := findingsDomainChart("巡检异常项分布", byDomain)
	if c == nil || c.Type != "pie" || c.Title != "巡检异常项分布" || c.Unit != "条" {
		t.Fatalf("图表规格异常: %+v", c)
	}
	want := []struct {
		label string
		val   float64
	}{{"network-analysis", 2}, {"io-analysis", 1}, {"memory-analysis", 1}}
	for i, w := range want {
		if c.Items[i].Label != w.label || c.Items[i].Value != w.val {
			t.Fatalf("第 %d 项应为 %s=%v: %+v", i, w.label, w.val, c.Items[i])
		}
	}
	if findingsDomainChart("空", nil) != nil || findingsDomainChart("空", map[string][]patrolFinding{}) != nil {
		t.Fatal("空 findings 应返回 nil")
	}
}
