package runner

// 批719 A 面：4 组装配 setter 的判据——零值=不改（与个体 With* 原语逐字等价），
// 非零=应用；配对参数（Audit 门+emitter、BYO、SpawnQuota）任一非零即整组应用。

import (
	"context"
	"testing"

	"github.com/oagentkit/toolgate/policy"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

func TestGroupOptionsZeroValueNoChange(t *testing.T) {
	base := &Runner{}
	base.WithTooling(ToolingOptions{})
	base.WithObservability(ObservabilityOptions{})
	base.WithGuards(GuardOptions{})
	base.WithPersistence(PersistenceOptions{})
	if base.toolTimeout != 0 || base.maskEnabled || base.skills != nil ||
		base.mcpDisabled != nil || base.mcpDisabledOf != nil || base.thinkingExtra != nil ||
		base.skillListBudget != 0 || base.artifactsBudget != 0 {
		t.Fatalf("零值 Tooling 不应改字段: timeout=%v mask=%v skills=%v", base.toolTimeout, base.maskEnabled, base.skills)
	}
	if base.usageSink != nil || base.traceC != nil || base.spawnSink != nil {
		t.Fatal("零值 Observability 不应改字段")
	}
	if base.guardEnabled || base.expertGate != nil || base.spawnCapacity != nil ||
		base.journal != nil || base.effects != nil || base.auditGate != nil ||
		base.auditEmitter != nil || base.noWaitEmitter != nil {
		t.Fatal("零值 Guards 不应改字段")
	}
	if base.todoStore != nil || base.memoryRecall != nil || base.engine != nil || base.byo != nil {
		t.Fatal("零值 Persistence 不应改字段")
	}
}

func TestGroupOptionsApplyNonZero(t *testing.T) {
	r := &Runner{}
	r.WithTooling(ToolingOptions{
		ToolTimeout:       1000,
		MCPDisabled:       map[string]bool{"srv": true},
		OutputMasking:     true,
		SkillListBudget:   7,
		ThinkingExtraBody: map[string]any{"k": "v"},
	})
	if r.toolTimeout != 1000 || !r.mcpDisabled["srv"] || !r.maskEnabled ||
		r.skillListBudget != 7 || r.thinkingExtra["k"] != "v" {
		t.Fatalf("非零 Tooling 应用失败: timeout=%v mask=%v budget=%v", r.toolTimeout, r.maskEnabled, r.skillListBudget)
	}

	r.WithObservability(ObservabilityOptions{UsageSink: func(llm.UsageRecord) {}})
	if r.usageSink == nil {
		t.Fatal("非零 Observability 应用失败")
	}

	// Guards：容量指针 + 专家闸 + 配对参数（只给 emit 也整组应用——与个体
	// WithAudit(nil, emit) 的无条件调用等价）。
	r.WithGuards(GuardOptions{SpawnCapacity: 4})
	if r.spawnCapacity == nil {
		t.Fatal("SpawnCapacity 应用失败")
	}
	r.WithGuards(GuardOptions{ExpertGate: func(context.Context, string) bool { return true }})
	if r.expertGate == nil {
		t.Fatal("ExpertGate 应用失败")
	}
	r.WithGuards(GuardOptions{AuditEmit: func(RunRequest, string, policy.Decision) {}})
	if r.auditEmitter == nil {
		t.Fatal("配对参数只给 emit 也应整组应用")
	}

	r.WithPersistence(PersistenceOptions{
		MemoryRecall: func(string, string, string) string { return "" },
	})
	if r.memoryRecall == nil {
		t.Fatal("非零 Persistence 应用失败")
	}
}
