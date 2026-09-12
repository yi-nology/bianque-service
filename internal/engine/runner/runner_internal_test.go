// 回归测试（内部包——toolsFor 未导出）：MCP 运行时禁用的过滤必须走局部变量，
// 严禁回写 Registry 共享的 AgentDef（此前 def.Tools = filtered 曾致禁用一次后
// 共享定义被永久截短，重新启用也无法恢复，且并发 Run 数据竞争）。
package runner

import (
	"context"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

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

// TestWithTimeoutForExpires 超时包装按时长生效；零值回落缺省 2m 不误伤快调用。
func TestWithTimeoutForExpires(t *testing.T) {
	slow := fakeSlowTool{delay: 50 * time.Millisecond}
	inv := WithTimeoutFor(10*time.Millisecond, slow)
	if _, err := inv.InvokableRun(context.Background(), "{}"); err == nil {
		t.Fatal("10ms 超时未生效")
	}
	// 零值回落默认：不应立刻超时
	ok := WithTimeoutFor(0, fakeSlowTool{delay: 1 * time.Millisecond})
	if _, err := ok.InvokableRun(context.Background(), "{}"); err != nil {
		t.Fatalf("零值超时应回落默认(2m): %v", err)
	}
}

// fakeSlowTool 最小可调用工具（若包内已有等价 fake 则复用）。
type fakeSlowTool struct{ delay time.Duration }

func (f fakeSlowTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: "fake_slow"}, nil
}
func (f fakeSlowTool) InvokableRun(ctx context.Context, args string, _ ...tool.Option) (string, error) {
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(f.delay):
		return "ok", nil
	}
}
