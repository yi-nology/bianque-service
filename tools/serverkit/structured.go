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

// SchemaProbeCredential probe_credential 出参契约：staged/authenticated 恒在
// （staged=true 表示连接参数取自平台注入的 staging，而非 ~/.ssh/config 兜底；
// authenticated=true 表示 SSH 认证握手真通过——不是 TCP 探活），host/reason
// 仅在有值时发（omitempty）。
const SchemaProbeCredential = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["staged", "authenticated"],
  "properties": {
    "host": {"type": "string"},
    "staged": {"type": "boolean"},
    "authenticated": {"type": "boolean"},
    "reason": {"type": "string"}
  }
}`

// SchemaRunReadonly run_readonly_command 出参契约（批次一百一十声明面扩张）：
// 裸载荷形态（readonly/approved 系不经 result.OK 包裹）anyOf 裸错误 dict——
// 键面=readonly.go runReadonlyPayload（command/output/truncated 恒在，
// exit_code/timed_out omitempty）∪ result.BareError。
const SchemaRunReadonly = `{
  "type": "object",
  "anyOf": [
    {
      "type": "object",
      "additionalProperties": false,
      "required": ["command", "output", "truncated"],
      "properties": {
        "command": {"type": "string"},
        "output": {"type": "string"},
        "exit_code": {"type": "integer"},
        "truncated": {"type": "boolean"},
        "timed_out": {"type": "boolean"}
      }
    },
    {
      "type": "object",
      "additionalProperties": false,
      "required": ["error"],
      "properties": {"error": {"type": "string"}}
    }
  ]
}`

// SchemaRunReadonlyBatch run_readonly_commands 批量出参（readonly.go
// runReadonlyBatchPayload，results 数组项同单条键面）。
const SchemaRunReadonlyBatch = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["results"],
  "properties": {
    "results": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["command", "output", "truncated"],
        "properties": {
          "command": {"type": "string"},
          "output": {"type": "string"},
          "exit_code": {"type": "integer"},
          "truncated": {"type": "boolean"},
          "timed_out": {"type": "boolean"}
        }
      }
    }
  }
}`

// SchemaRunApproved run_approved_command 出参契约（approved.go
// runApprovedPayload：较 readonly 多恒在的 approval_id）anyOf 裸错误 dict。
const SchemaRunApproved = `{
  "type": "object",
  "anyOf": [
    {
      "type": "object",
      "additionalProperties": false,
      "required": ["command", "approval_id", "output", "truncated"],
      "properties": {
        "command": {"type": "string"},
        "approval_id": {"type": "string"},
        "output": {"type": "string"},
        "exit_code": {"type": "integer"},
        "truncated": {"type": "boolean"},
        "timed_out": {"type": "boolean"}
      }
    },
    {
      "type": "object",
      "additionalProperties": false,
      "required": ["error"],
      "properties": {"error": {"type": "string"}}
    }
  ]
}`

// SchemaRunApprovedBatch run_approved_commands 批量出参（approved.go _s handler
// 内联 {results:[runApprovedPayload]}）。
const SchemaRunApprovedBatch = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["results"],
  "properties": {
    "results": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["command", "approval_id", "output", "truncated"],
        "properties": {
          "command": {"type": "string"},
          "approval_id": {"type": "string"},
          "output": {"type": "string"},
          "exit_code": {"type": "integer"},
          "truncated": {"type": "boolean"},
          "timed_out": {"type": "boolean"}
        }
      }
    }
  }
}`

// SchemaTerminalSession terminal_session 出参契约：_ok/_err 信封（terminalx 走
// result.OK/Err 包裹），data 按 action 三形态 anyOf——created{session_id,host} /
// closed{closed} / list{sessions:[SessionView 五键全在]}。
const SchemaTerminalSession = `{
  "type": "object",
  "anyOf": [
    {
      "type": "object",
      "additionalProperties": false,
      "required": ["success", "data"],
      "properties": {
        "success": {"const": true},
        "data": {
          "anyOf": [
            {
              "type": "object",
              "additionalProperties": false,
              "required": ["session_id", "host"],
              "properties": {
                "session_id": {"type": "string"},
                "host": {"type": "string"}
              }
            },
            {
              "type": "object",
              "additionalProperties": false,
              "required": ["closed"],
              "properties": {"closed": {"type": "string"}}
            },
            {
              "type": "object",
              "additionalProperties": false,
              "required": ["sessions"],
              "properties": {
                "sessions": {
                  "type": "array",
                  "items": {
                    "type": "object",
                    "additionalProperties": false,
                    "required": ["session_id", "host", "cwd", "created_at", "last_active"],
                    "properties": {
                      "session_id": {"type": "string"},
                      "host": {"type": "string"},
                      "cwd": {"type": "string"},
                      "created_at": {"type": "number"},
                      "last_active": {"type": "number"}
                    }
                  }
                }
              }
            }
          ]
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
    }
  ]
}`
