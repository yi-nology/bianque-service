package scheduler

// 扇出子协程 panic 收敛单测（内部包测试，跑在编排包内才能直调私有方法）：
// 零值 Scheduler 的 runAgentStep 在 Registry.Get 处必然 panic（nil 指针）——
// runFanoutChild 必须接住并产出 degradedReport。此前扇出协程无 recover，
// 子环节 panic 会杀死整个进程（所有在编会话含 waiting_approval 同时搁浅）。

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestRunFanoutChildRecoversPanic(t *testing.T) {
	s := &Scheduler{} // deps 零值：Reg 为 nil，runAgentStep 内必然 panic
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
