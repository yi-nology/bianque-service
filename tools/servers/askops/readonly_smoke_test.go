// run_readonly_command 端到端冒烟：经 serverkit.Build 的进程内 MCP 协议面
// （HandleMessage tools/call，不走注入），本机真实执行——覆盖「注册表 → 词法 →
// 守卫 → 真实本地执行内核 → 标记解析 → JSON 形态」全链路。不依赖网络与 SSH，
// 命令恒为无副作用只读形态，CI 安全。
package askops_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/server"

	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
	"git.enjoye.top/enjoydream/bianque/tools/servers/askops"
)

// callToolMCP 协议面调工具，返回 content[0].text 与 isError。
func callToolMCP(t *testing.T, srv *server.MCPServer, args string) (string, bool) {
	t.Helper()
	req := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"run_readonly_command","arguments":` + args + `}}`
	resp := srv.HandleMessage(context.Background(), json.RawMessage(req))
	b, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}
	var m struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
		Error any `json:"error"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal %s: %v", b, err)
	}
	if m.Error != nil {
		t.Fatalf("协议层 error: %s", b)
	}
	if len(m.Result.Content) != 1 {
		t.Fatalf("content 应单条: %s", b)
	}
	return m.Result.Content[0].Text, m.Result.IsError
}

func TestRunReadonlyCommandSmokeAccept(t *testing.T) {
	srv := serverkit.Build("ask-ops@smoke", "0.1.0", askops.Register)
	if srv == nil {
		t.Fatal("Build nil")
	}
	text, isErr := callToolMCP(t, srv, `{"host":"localhost","command":"echo bianque-smoke | grep bianque"}`)
	if isErr {
		t.Fatalf("应非 isError: %s", text)
	}
	// 真实本地执行：管道语义 + 退出码标记解析均须成立。
	if !strings.Contains(text, `"output":"bianque-smoke"`) {
		t.Fatalf("output 应含真实执行结果: %s", text)
	}
	if !strings.Contains(text, `"exit_code":0`) {
		t.Fatalf("exit_code 应 0: %s", text)
	}
	if strings.Contains(text, "__BQ_RC_") {
		t.Fatalf("标记应被剥离: %s", text)
	}
}

func TestRunReadonlyCommandSmokeReject(t *testing.T) {
	srv := serverkit.Build("ask-ops@smoke2", "0.1.0", askops.Register)
	text, isErr := callToolMCP(t, srv, `{"host":"localhost","command":"echo x; rm -rf /"}`)
	if isErr {
		t.Fatalf("业务拒绝应 isError=false: %s", text)
	}
	if !strings.Contains(text, `"error"`) || !strings.Contains(text, "injection guard") {
		t.Fatalf("应回注入防线错误: %s", text)
	}
}

// TestRunReadonlyCommandSmokeStderrVisible 失败可观测性端到端钉：命令失败原因
// 走 stderr，逐段 2>&1 合并后必须随 output 回传（此前 stderr 静默丢弃=LLM
// 只见空 output 盲猜）。
func TestRunReadonlyCommandSmokeStderrVisible(t *testing.T) {
	srv := serverkit.Build("ask-ops@smoke3", "0.1.0", askops.Register)
	text, isErr := callToolMCP(t, srv, `{"host":"localhost","command":"ls /definitely-not-here-bianque-smoke"}`)
	if isErr {
		t.Fatalf("应非 isError: %s", text)
	}
	if !strings.Contains(text, "No such file or directory") {
		t.Fatalf("stderr 失败原因应合并进 output: %s", text)
	}
	if !strings.Contains(text, `"exit_code":`) {
		t.Fatalf("应有 exit_code 字段: %s", text)
	}
}
