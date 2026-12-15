package runner

// 工具名**暴露名 vs 裸名**的判据契约（批次四百五十六）。
//
// ⭐ 背景：mcpkit v0.9.0 起，工具的 `Info().Name` 是**暴露名**（`server.裸名`），
// 而本仓多处判据要按**裸名**的语义跑。两种形态混用 ⇒ 判据**静默失配**
// （不报错、闸门照过），比报错更坏。
//
// ⭐ 三个真实破口（修复前）：
//
//  1. `stepToolsetMutating`：动词启发式按 `_` 分段找 "run"/"delete"…
//     ⇒ 暴露名里动词段被 server 前缀粘住 ⇒ 变更类工具被判成只读
//     ⇒ **重试守卫放行** ⇒ 已执行过的破坏性命令被再跑一遍；
//  2. `InvokeTool` 的工具定位：拿裸名与暴露名比 ⇒ 恒「工具不可用」；
//  3. `ToolAvailable`：同上 ⇒ 链模板工具存在性校验恒报缺失。

import (
	"context"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

// exposedNameTool 返回指定 Info().Name 的工具桩（暴露名形态可自由构造）。
type exposedNameTool struct{ infoName string }

func (t exposedNameTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: t.infoName}, nil
}

func (t exposedNameTool) InvokableRun(_ context.Context, _ string, _ ...tool.Option) (string, error) {
	return "", nil
}

func TestStepToolsetMutating按裸名判变更类(t *testing.T) {
	// ⭐ 核心用例：暴露名形态的破坏性工具必须**被判成变更类**。
	// 修复前：IsMutatingTool("ask-ops.run_approved_command")=false（动词段被粘住）
	// ⇒ 返回 false ⇒ 重试守卫放行 ⇒ 破坏性命令可被重跑。
	if !stepToolsetMutating([]tool.BaseTool{exposedNameTool{infoName: "ask-ops.run_approved_command"}}, nil) {
		t.Fatal("暴露名形态的变更类工具必须判为 mutating（否则重试守卫放行 ⇒ 破坏性命令被再跑一遍）")
	}
}

func TestStepToolsetMutating只读工具不判变更类(t *testing.T) {
	// 只读工具（注解豁免面）：命名空间形态下也不该被判成变更类。
	if stepToolsetMutating([]tool.BaseTool{exposedNameTool{infoName: "ask-ops.get_performance_snapshot"}}, nil) {
		t.Fatal("只读工具不应被判成 mutating")
	}
}

func TestStepToolsetMutating白名单按裸名命中(t *testing.T) {
	// 编排面只读白名单按**裸名**建键 ⇒ 命名空间形态下也要能命中豁免。
	if stepToolsetMutating([]tool.BaseTool{exposedNameTool{infoName: "ask-ops.run_analyzers"}}, nil) {
		t.Fatal("白名单内工具（run_analyzers）应豁免为只读")
	}
}

func TestToolIsRaw按server精确比较(t *testing.T) {
	cases := []struct {
		exposed, server, raw string
		want                 bool
	}{
		{"ask-ops.run_readonly_commands", "ask-ops", "run_readonly_commands", true},
		{"run_readonly_commands", "ask-ops", "run_readonly_commands", true}, // 旧形态兼容
		{"other.run_readonly_commands", "ask-ops", "run_readonly_commands", false},
		{"ask-ops.run_readonly_command", "ask-ops", "run_readonly_commands", false},
		{"", "ask-ops", "run_readonly_commands", false},
	}
	for _, c := range cases {
		if got := toolIsRaw(c.exposed, c.server, c.raw); got != c.want {
			t.Fatalf("toolIsRaw(%q,%q,%q)=%v，期望 %v", c.exposed, c.server, c.raw, got, c.want)
		}
	}
}

// r6 实弹根修：readonlyTools 双形态键（暴露名+裸名）——模型经别名调裸名占绝对多数
// （r6 Qwen4 实弹 381/386 次），只登记暴露名会让 stepToolsetMutating 与
// sideEffectObserver 双双失配。
func TestMarkReadonlyTool双形态键(t *testing.T) {
	m := map[string]bool{}
	markReadonlyTool(m, "ask-ops.run_readonly_commands")
	if !m["ask-ops.run_readonly_commands"] || !m["run_readonly_commands"] {
		t.Fatalf("双形态键应同时登记: %v", m)
	}
	markReadonlyTool(m, "run_analyzers")
	if !m["run_analyzers"] {
		t.Fatalf("裸名输入应原键登记: %v", m)
	}
	markReadonlyTool(nil, "x")
	markReadonlyTool(m, "")
}

func TestStepToolsetMutating只读表双形态命中(t *testing.T) {
	ro := map[string]bool{}
	markReadonlyTool(ro, "ask-ops.run_readonly_commands")
	if stepToolsetMutating([]tool.BaseTool{exposedNameTool{infoName: "ask-ops.run_readonly_commands"}}, ro) {
		t.Fatal("暴露名只读工具应经双形态表豁免")
	}
	if stepToolsetMutating([]tool.BaseTool{exposedNameTool{infoName: "run_readonly_commands"}}, ro) {
		t.Fatal("裸名只读工具应经双形态表豁免")
	}
}
