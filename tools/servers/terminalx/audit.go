// 审计日志：terminal-assistant audit.py 的 Go 等价物——所有工具调用的 JSONL
// 追加写。落点为 <exe 目录>/logs/audit.log（env AIOPS_AUDIT_DIR 覆盖）；
// Python 写在源码旁目录而二进制无源码目录，此为记录在案的偏差。
//
// 行格式与 Python json.dumps(record, ensure_ascii=False) 逐字节对齐：
//   - 字段序 ts/host/tool/command/exit_code/confirmed/session_id[/error_code]
//     （error_code 仅在非空时出现；session_id 无值 → null）；
//   - 默认分隔符带空格（", " 与 ": "）；
//   - ensure_ascii=False：HTML 字符与 UTF-8 原样（编码器须关 HTML 转义）；
//   - ts 为 RFC3339 UTC（Python isoformat：微秒非零带 6 位小数、为零则无小数，
//     偏移以 "+00:00" 呈现）。
//
// 写前递归建目录（Python 每次调用前 makedirs 同语义）；写失败不中断业务
// （Python 同样会把 IO 异常抛给工具层，本侧降级为日志——审计不得反噬执行，
// 记录在案的偏差）。
//
// 真相源：terminal-assistant/audit.py 全文（38 行）。
package terminalx

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// AuditOp 单条审计记录（exit_code 仅在拿到退出码时非 nil；错误分支无 rc →
// nil，JSON null 与 Python None 一致；SessionID/ErrorCode 空串等价 Python None/空）。
type AuditOp struct {
	Host      string
	Tool      string
	Command   string
	ExitCode  *int
	Confirmed bool
	SessionID string
	ErrorCode string
	// RequestContext 请求侧上下文（批次五十六 B：宿主经 _meta 透传的
	// com.bianque/* 键；空=不渲染该字段——保持与 Python 基线逐字节对齐，
	// 对拍请求不带 _meta 时行格式不变）。
	RequestContext map[string]string
}

// auditNow 审计时钟源，测试可注入。
var auditNow = func() time.Time { return time.Now() }

// auditDir 落盘目录：env AIOPS_AUDIT_DIR 覆盖；否则 <exe 目录>/logs；
// exe 路径不可得回退相对 logs/。
func auditDir() string {
	if d := os.Getenv("AIOPS_AUDIT_DIR"); d != "" {
		return d
	}
	if exe, err := os.Executable(); err == nil {
		return filepath.Join(filepath.Dir(exe), "logs")
	}
	return "logs"
}

// Audit 追加一条审计记录到 <dir>/audit.log（JSONL）。写前 makedirs；IO 失败
// 记日志不中断调用方业务。
func Audit(op AuditOp) {
	dir := auditDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("audit: mkdir %s: %v", dir, err)
		return
	}
	path := filepath.Join(dir, "audit.log")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		log.Printf("audit: open %s: %v", path, err)
		return
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(auditLine(op) + "\n"); err != nil {
		log.Printf("audit: write %s: %v", path, err)
	}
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
