package mcpclient_test

// 手工冒烟（依赖本机 bianque-tools Go 二进制，CI 自动跳过）：
//   go test ./internal/mcpclient/ -run TestAskOpsRealSmoke -v
// 直接驱动 ask-ops MCP 工具（绕过 LLM），验证真实采集链路。
// 二进制定位：优先 env KYAIOPS_TOOLS_BIN，缺省探测 make cross 产物路径。

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/tool"

	agentkitmcp "git.enjoye.top/enjoydream/agentkit/mcp"
)

const defaultBianqueToolsBin = "/Users/zhangyi/my_project/lacus/bianque-tools/dist/bianque-tools-darwin-arm64"

func bianqueToolsBin(t *testing.T) string {
	t.Helper()
	if bin := os.Getenv("BIANQUE_TOOLS_BIN"); bin != "" {
		return bin
	}
	if bin := os.Getenv("KYAIOPS_TOOLS_BIN"); bin != "" { // 旧名兼容一版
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
		Env:     []string{"KYAIOPS_SSH_USER"},
		Timeout: 30 * time.Second,
	})
	defer pool.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	tools, err := pool.Tools(ctx, []agentkitmcp.ToolSpec{{Server: "ask-ops"}})
	if err != nil {
		t.Fatalf("MCP 建连/取工具失败: %v", err)
	}
	t.Logf("ask-ops 暴露工具 %d 个", len(tools))

	var snapshot tool.InvokableTool
	names := []string{}
	for _, tl := range tools {
		it, ok := tl.(tool.InvokableTool)
		if !ok {
			continue
		}
		info, err := it.Info(ctx)
		if err != nil {
			continue
		}
		names = append(names, info.Name)
		if info.Name == "ask-ops_get_performance_snapshot" || info.Name == "get_performance_snapshot" {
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
	defer pool.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	tools, err := pool.Tools(ctx, []agentkitmcp.ToolSpec{{Server: "terminal-assistant", Allow: []string{"shell_execute"}}})
	if err != nil || len(tools) == 0 {
		t.Fatalf("shell_execute 绑定失败: %v", err)
	}
	inv, ok := tools[0].(tool.InvokableTool)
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
