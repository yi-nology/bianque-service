// 审计日志：terminal-assistant audit.py 的 Go 等价物——所有工具调用的 JSONL
// 追加写。落点为 <exe 目录>/logs/audit.log（env AIOPS_AUDIT_DIR 覆盖）；
// Python 写在源码旁目录而二进制无源码目录，此为记录在案的偏差。
//
// 行格式与 Python json.dumps(record, ensure_ascii=False) 逐字节对齐：
//   - 字段序 ts/host/tool/command/exit_code/confirmed/session_id[/error_code]
//     （error_code 仅在非空时出现；session_id 无值 → null）；
//   - 默认分隔符带空格（", " 与 ": "）；
//   - ensure_ascii=False：HTML 字符与 UTF-8 原样（编码器须关 HTML 转义）；
//   - ts 为 RFC3339 UTC。
//
// 写前递归建目录；写失败不中断业务
// 。
package terminalx

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/bianque/tools/auditlog"
)

// AuditOp 单条审计记录。
type AuditOp struct {
	Host      string
	Tool      string
	Command   string
	ExitCode  *int
	Confirmed bool
	SessionID string
	ErrorCode string
	// RequestContext 请求侧上下文。
	RequestContext map[string]string
}

// auditNow 审计时钟源，测试可注入。
var auditNow = func() time.Time { return time.Now() }

// Audit 追加一条审计记录到 <dir>/audit.log（JSONL）。落盘骨架单源
// tools/auditlog（目录解析/建目录/追加写/失败不中断，2026-10-03 复用批——
// askops 变更面审计同骨架）；行渲染留本包（Python 逐字节契约）。
func Audit(op AuditOp) {
	auditlog.Append("audit", auditlog.Dir(), "audit.log", auditLine(op))
}

// auditLine 渲染一条记录（无尾换行），与 Python json.dumps(..., ensure_ascii=False)
// 逐字节对齐（见包注释）。
func auditLine(op AuditOp) string {
	rc := "null"
	if op.ExitCode != nil {
		rc = pythonValue(*op.ExitCode)
	}
	sid := "null"
	if op.SessionID != "" {
		sid = pythonValue(op.SessionID)
	}
	fields := []string{
		`"ts": ` + pythonValue(pyTimestamp(auditNow().UTC())),
		`"host": ` + pythonValue(op.Host),
		`"tool": ` + pythonValue(op.Tool),
		`"command": ` + pythonValue(op.Command),
		`"exit_code": ` + rc,
		`"confirmed": ` + pythonValue(op.Confirmed),
		`"session_id": ` + sid,
	}
	if op.ErrorCode != "" {
		fields = append(fields, `"error_code": `+pythonValue(op.ErrorCode))
	}
	if len(op.RequestContext) > 0 {
		fields = append(fields, `"request_context": `+pythonValue(op.RequestContext))
	}
	return "{" + strings.Join(fields, ", ") + "}"
}

// pyTimestamp Python datetime.isoformat()（UTC）等价：微秒非零 → 6 位小数
// （含尾零），为零 → 无小数；偏移固定 "+00:00"（入参须为 UTC）。
func pyTimestamp(t time.Time) string {
	base := t.Format("2006-01-02T15:04:05")
	if micro := t.Nanosecond() / 1000; micro != 0 {
		base = fmt.Sprintf("%s.%06d", base, micro)
	}
	return base + "+00:00"
}

// pythonValue 单值 JSON 编码（ensure_ascii=False 语义：不转义 HTML 字符，
// UTF-8 原样；编码器尾部换行剔除）。
func pythonValue(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(buf.String(), "\n")
}
