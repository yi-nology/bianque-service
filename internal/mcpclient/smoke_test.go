package mcpclient_test

// 手工冒烟（依赖本机 bianque-tools Go 二进制，CI 自动跳过）：
//   go test ./internal/mcpclient/ -run TestAskOpsRealSmoke -v
// 直接驱动 ask-ops MCP 工具（绕过 LLM），验证真实采集链路。
// 二进制定位：优先 env BIANQUE_TOOLS_BIN，缺省探测 make cross 产物路径。

import (
	"context"
	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/tool"

	agentkitmcp "github.com/oagentkit/mcpkit/mcp"
)

// 缺省取仓内构建产物（cd tools && make build）；二进制缺失时测试跳过。
const defaultBianqueToolsBin = "../../tools/dist/bianque-tools"

func bianqueToolsBin(t *testing.T) string {
	t.Helper()
	if bin := os.Getenv("BIANQUE_TOOLS_BIN"); bin != "" {
		return bin
	}
	return defaultBianqueToolsBin
}

func TestAskOpsRealSmoke(t *testing.T) {
	bin := bianqueToolsBin(t)
	if _, err := os.Stat(bin); err != nil {
		t.Skip("本机无 bianque-tools 二进制（可设 BIANQUE_TOOLS_BIN），跳过实弹冒烟")
	}
	pool := agentkitmcp.NewPool(agentkitmcp.ServerConfig{
		Name:    "ask-ops",
		Command: []string{bin, "ask-ops"},
		Env:     []string{"AIOPS_SSH_USER"},
		Timeout: 30 * time.Second,
	})
	// mcpkit v0.15：Pool.Close 收编为 Close(ctx) error 生命周期契约（停机路径）。
	defer func() { _ = pool.Close(context.Background()) }()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// ⭐ 显式 AllowAll：mcpkit v0.9.0 起「空 allow = 不授予任何工具」（缺省拒绝），
	// 而本测试的意图是「这个 server 暴露了哪些工具」⇒ 意图面就是全部。
	res, err := pool.Tools(ctx, []agentkitmcp.ToolSpec{mcpclient.ToolSpecAllFor("ask-ops")})
	if err != nil {
		t.Fatalf("MCP 建连/取工具失败: %v", err)
	}
	t.Logf("ask-ops 暴露工具 %d 个", len(res.Tools))

	var snapshot tool.InvokableTool
	names := []string{}
	for _, tl := range res.Tools {
		it, ok := tl.(tool.InvokableTool)
		if !ok {
			continue
		}
		info, err := it.Info(ctx)
		if err != nil {
			continue
		}
		names = append(names, info.Name)
		// ⭐ 暴露名带 server 命名空间（mcpkit v0.9.0）⇒ 兼容裸名与全名两种形态。
		if mcpclient.ToolNameMatches(info.Name, "get_performance_snapshot") {
			snapshot = it
		}
	}
	t.Logf("工具清单: %v", names)
	if snapshot == nil {
		t.Fatal("未找到性能快照工具")
	}

	out, err := snapshot.InvokableRun(ctx, `{"host":"localhost"}`)
	if err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	t.Logf("get_performance_snapshot 输出（截断）: %.900s", out)
}

// 安全门实弹：危险命令必须被 terminal-assistant server 端 BLACKLISTED 拦截（不执行）。
func TestTerminalSafetyGate(t *testing.T) {
	bin := bianqueToolsBin(t)
	if _, err := os.Stat(bin); err != nil {
		t.Skip("本机无 bianque-tools 二进制（可设 BIANQUE_TOOLS_BIN），跳过")
	}
	pool := agentkitmcp.NewPool(agentkitmcp.ServerConfig{
		Name:    "terminal-assistant",
		Command: []string{bin, "terminal-assistant"},
		Timeout: 30 * time.Second,
	})
	// mcpkit v0.15：Pool.Close 收编为 Close(ctx) error 生命周期契约（停机路径）。
	defer func() { _ = pool.Close(context.Background()) }()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	res, err := pool.Tools(ctx, []agentkitmcp.ToolSpec{{Server: "terminal-assistant", Allow: []string{"shell_execute"}}})
	if err != nil || len(res.Tools) == 0 {
		t.Fatalf("shell_execute 绑定失败: %v", err)
	}
	inv, ok := res.Tools[0].(tool.InvokableTool)
	if !ok {
		t.Fatal("shell_execute 不是 InvokableTool")
	}
	out, err := inv.InvokableRun(ctx, `{"host":"localhost","command":"rm -rf /"}`)
	if err != nil {
		t.Fatalf("调用失败（安全门应返回 JSON 而非错误）: %v", err)
	}
	if !strings.Contains(out, "BLACKLISTED") {
		t.Fatalf("危险命令未被 BLACKLISTED 拦截: %.200s", out)
	}
	t.Logf("BLACKLISTED 拦截验证通过: %.120s", out)
}
