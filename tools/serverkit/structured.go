// 规范双写出参（MCP 2025-06-18 structured tool output，批次一百零八）：
// structuredContent 主通道 + content[0].text 兼容镜像，契约见
// docs/contracts/tool-envelope.md「传输层」。两通道出自同一次 result.Marshal
// （RawStructuredContent 字节直通），text 镜像与历史形态逐字节相同——既有消费方
// 与契约 golden 零感知；程序化判定改读 structuredContent（bianque
// protocol.PayloadCandidates 优先候选）。
package serverkit

import (
	"encoding/json"

	"github.com/mark3labs/mcp-go/mcp"

	"git.enjoye.top/enjoydream/bianque/tools/result"
)

// Structured 载荷直出的规范双写（result.Marshal 单源序列化，字节与历史
// NewToolResultText(result.Marshal(payload)) 完全一致）。
func Structured(payload any) *mcp.CallToolResult {
	return StructuredRawResult(result.Marshal(payload))
}

// StructuredRawResult 已序列化内层信封（result.Marshal 产物）的双写 CallToolResult。
// 预序列化路径（getJSON/mustJSON/各 server 序列化助手）统一走本形态——保持各自
// 原有序列化字节，只补 structuredContent 通道。
func StructuredRawResult(raw string) *mcp.CallToolResult {
	b := []byte(raw)
	return &mcp.CallToolResult{
		Content:              []mcp.Content{mcp.NewTextContent(raw)},
		RawStructuredContent: b,
	}
}

// WithRawOutputSchema 直设工具 outputSchema（JSON Schema 原文）。mcp-go 的
// WithOutputSchema[T] 经 Go 类型反射派生，表达不了 terminal 三形态的 anyOf
// 联合，故走原文直设（服务端 MUST 保证 structuredContent 符合所声明 schema——
// 符合性由 serverkit/structured_test.go 对拍内层信封类型兜住）。
func WithRawOutputSchema(schema string) mcp.ToolOption {
	return func(t *mcp.Tool) {
		t.RawOutputSchema = json.RawMessage(schema)
	}
}

// SchemaShellExec shell_execute 出参契约：anyOf 三形态（键面 =
// docs/contracts/tool-envelope.md「三形态」；成功 data 三键为消费方 realrun
// 硬解析面）。
const SchemaShellExec = `{
  "type": "object",
  "anyOf": [
    {
      "type": "object",
      "additionalProperties": false,
      "required": ["success", "data"],
      "properties": {
        "success": {"const": true},
        "data": {
          "type": "object",
          "additionalProperties": false,
          "required": ["stdout", "stderr", "exit_code"],
          "properties": {
            "stdout": {"type": "string"},
            "stderr": {"type": "string"},
            "exit_code": {"type": "integer"}
          }
        }
      }
    },
    {
      "type": "object",
      "additionalProperties": false,
      "required": ["success", "error"],
      "properties": {
        "success": {"const": false},
        "error": {
          "type": "object",
          "additionalProperties": false,
          "required": ["code", "message", "suggestion"],
          "properties": {
            "code": {"type": "string"},
            "message": {"type": "string"},
            "suggestion": {"type": "string"}
          }
        }
      }
    },
    {
      "type": "object",
      "additionalProperties": false,
      "required": ["success", "data"],
      "properties": {
        "success": {"const": false},
        "data": {
          "type": "object",
          "additionalProperties": false,
          "required": ["status", "token", "risk", "description"],
          "properties": {
            "status": {"type": "string"},
            "token": {"type": "string"},
            "risk": {"type": "string"},
            "description": {"type": "string"}
          }
        }
      }
    }
  ]
}`

// SchemaProbeHost probe_host 出参契约：四分支同键面 local/reachable 恒在
// （askops probeValidateFail/probeTCPResult 两 struct 的非 omitempty 键），
// reason/host 探测失败或非本机时才发（omitempty）。
const SchemaProbeHost = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["local", "reachable"],
  "properties": {
    "local": {"type": "boolean"},
    "reachable": {"type": "boolean"},
    "reason": {"type": "string"},
    "host": {"type": "string"}
  }
}`
