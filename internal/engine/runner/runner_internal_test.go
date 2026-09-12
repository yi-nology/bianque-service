// 回归测试（内部包——toolsFor 未导出）：MCP 运行时禁用的过滤必须走局部变量，
// 严禁回写 Registry 共享的 AgentDef（此前 def.Tools = filtered 曾致禁用一次后
// 共享定义被永久截短，重新启用也无法恢复，且并发 Run 数据竞争）。
package runner

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/agentkit/agentrun"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

func testRunnerForTools(t *testing.T) *Runner {
	t.Helper()
	reg, err := agents.LoadFS(5)
	if err != nil {
		t.Fatal(err)
	}
	return NewRunner(reg, nil, nil) // pool=nil：MCP spec 被过滤后仅返回内置工具
}

// TestToolsForDoesNotMutateSharedDef 禁用 server 过滤不回写共享 def；恢复后工具授予完整。
func TestToolsForDoesNotMutateSharedDef(t *testing.T) {
	r := testRunnerForTools(t)
	def, ok := r.reg.Get("specialists/io-analysis")
	if !ok {
		t.Fatal("io-analysis 未注册")
	}
	before := len(def.Tools)
	if before == 0 {
		t.Fatal("夹具应含 MCP 工具授予")
	}
	// 禁用其依赖的 server 再过滤。
	r.WithMCPDisabled(map[string]bool{"ask-ops": true})
	if _, err := r.toolsFor(context.Background(), def); err != nil {
		t.Fatal(err)
	}
	if got := len(def.Tools); got != before {
		t.Fatalf("共享 def 被突变: before=%d after=%d", before, got)
	}
	// 解禁后再过滤：授予完整（过滤无叠加效应）。
	r.WithMCPDisabled(nil)
	if _, err := r.toolsFor(context.Background(), def); err != nil {
		t.Fatal(err)
	}
	if got := len(def.Tools); got != before {
		t.Fatalf("解禁后 def 仍被截短: %d != %d", got, before)
	}
	// 并发 Run 形态的竞态烟测（-race 下验证无共享写）。
	r.WithMCPDisabled(map[string]bool{"ask-ops": true})
	done := make(chan struct{})
	for i := 0; i < 8; i++ {
		go func() {
			defer func() { done <- struct{}{} }()
			for j := 0; j < 20; j++ {
				_, _ = r.toolsFor(context.Background(), def)
			}
		}()
	}
	for i := 0; i < 8; i++ {
		<-done
	}
	if got := len(def.Tools); got != before {
		t.Fatalf("并发后 def 被突变: %d != %d", got, before)
	}
}

// TestMutatingTool 变更类工具判定（重试守卫的数据面，内核已沉淀 agentrun v0.9.4）：
// 执行/重启/写入类命中；只读采集与技能加载不命中——守卫语义偏保守，歧义按变更处理
// （副作用双跑的代价更高）。bianque 侧留存断言，锁住库语义与调用面的契约。
func TestMutatingTool(t *testing.T) {
	cases := map[string]bool{
		"shell_execute":            true,
		"restart_service":          true,
		"kill_process":             true,
		"write_file":               true,
		"systemctl_reboot":         true,
		"get_performance_snapshot": false,
		"search_knowledge":         false,
		"use_skill":                false,
		"script_validate":          false,
	}
	for name, want := range cases {
		if got := agentrun.IsMutatingTool(name); got != want {
			t.Fatalf("IsMutatingTool(%q) = %v, 期望 %v", name, got, want)
		}
	}
}
