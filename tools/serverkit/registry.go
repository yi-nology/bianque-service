// outputSchema 声明注册表（批次一百一十一）：(server, tool) → outputSchema JSON
// 原文，MCP 2025-06-18 structured tool output 的声明单源。
//
// 双端同源消费——server 侧 Registrar.Add 据此自动挂接（tools/list 线上声明），
// bianque 消费侧（internal/engine/protocol.ValidateStructured）据同表做客户端
// SHOULD 校验。同 Go 模块编译进双方，声明与消费不可能漂移；绕开 tools/list 线上
// 透传（mcp-go ToolArgumentsSchema 类型化反序列化丢 anyOf——有损，不可用作通道）。
//
// 入册纪律：schema 必须逐工具对拍载荷后加（各 server 包内 conformance 测试，
// 正例=真实 payload 序列化产物、反例=漂移全拒）；动态键/上游透传/action 异构
// 载荷不声明（清单见 docs/contracts/tool-envelope.md「outputSchema 声明」）。
package serverkit

import (
	"encoding/json"

	"github.com/mark3labs/mcp-go/mcp"
)

var outputSchemas = map[string]string{
	"terminal-assistant/shell_execute":    SchemaShellExec,
	"terminal-assistant/terminal_session": SchemaTerminalSession,
	"ask-ops/probe_host":                  SchemaProbeHost,
	"ask-ops/probe_credential":            SchemaProbeCredential,
	"ask-ops/run_readonly_command":        SchemaRunReadonly,
	"ask-ops/run_readonly_commands":       SchemaRunReadonlyBatch,
	"ask-ops/run_approved_command":        SchemaRunApproved,
	"ask-ops/run_approved_commands":       SchemaRunApprovedBatch,
	"decisionx/decide":                    SchemaDecide,
}

// OutputSchema 查工具的声明 schema。无声明（ok=false）= 消费侧不校验——合法态，
// 非缺失（第三方/未声明工具的 structuredContent 不做客户端校验）。
func OutputSchema(server, tool string) (string, bool) {
	s, ok := outputSchemas[server+"/"+tool]
	return s, ok
}

// attachOutputSchema 注册表自动挂接：Add 时按注册表回填 RawOutputSchema；手设
// 不一致=注册即 panic——契约漂移在部署窗口（server 启动）暴露，不等消费方假绿。
func attachOutputSchema(server string, t *mcp.Tool) {
	want, ok := outputSchemas[server+"/"+t.Name]
	if !ok {
		return
	}
	if t.RawOutputSchema != nil && string(t.RawOutputSchema) != want {
		panic("serverkit: 工具 " + server + "/" + t.Name + " 手设 outputSchema 与注册表声明不一致")
	}
	t.RawOutputSchema = json.RawMessage(want)
}
