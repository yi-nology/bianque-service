package serverkit

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
)

// TestOutputSchemaLookup 注册表查找：七件在册工具全命中，未知组合落空。
func TestOutputSchemaLookup(t *testing.T) {
	for _, key := range []struct{ server, tool string }{
		{"terminal-assistant", "shell_execute"},
		{"terminal-assistant", "terminal_session"},
		{"ask-ops", "probe_host"},
		{"ask-ops", "run_readonly_command"},
		{"ask-ops", "run_readonly_commands"},
		{"ask-ops", "run_approved_command"},
		{"ask-ops", "run_approved_commands"},
	} {
		s, ok := OutputSchema(key.server, key.tool)
		if !ok || !strings.Contains(s, `"type": "object"`) {
			t.Errorf("%s/%s 查找失败或非 object schema", key.server, key.tool)
		}
	}
	if _, ok := OutputSchema("ask-ops", "get_hardware_inventory"); ok {
		t.Error("未在册工具不应命中（动态键不声明）")
	}
	if _, ok := OutputSchema("no-such-server", "shell_execute"); ok {
		t.Error("未知 server 不应命中")
	}
}

// TestAttachOutputSchema 注册表自动挂接：在册工具回填 RawOutputSchema；未在册
// 不动；手设与注册表不一致=panic（契约漂移在 server 启动窗口暴露）。
func TestAttachOutputSchema(t *testing.T) {
	tool := &mcp.Tool{Name: "shell_execute"}
	attachOutputSchema("terminal-assistant", tool)
	if len(tool.RawOutputSchema) == 0 {
		t.Fatal("在册工具未自动挂接 outputSchema")
	}
	if string(tool.RawOutputSchema) != SchemaShellExec {
		t.Error("挂接内容与注册表声明不一致")
	}

	off := &mcp.Tool{Name: "get_hardware_inventory"}
	attachOutputSchema("ask-ops", off)
	if off.RawOutputSchema != nil {
		t.Error("未在册工具不应被挂接")
	}

	defer func() {
		if recover() == nil {
			t.Error("手设与注册表不一致应 panic")
		}
	}()
	bad := &mcp.Tool{Name: "shell_execute", RawOutputSchema: json.RawMessage(`{"type":"string"}`)}
	attachOutputSchema("terminal-assistant", bad)
}
