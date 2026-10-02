// 变更面审计：run_approved_command(_s) 全路径（拒绝/失败/成功）的 JSONL
// 追加写。terminalx audit.go 模式平移（terminalx 的 Audit 为包私有，askops
// 自持一份变更面口径——字段面向审批回联：approval_id/nonce/逐条退出码）。
//
// 落点：env AIOPS_AUDIT_DIR 覆盖，否则 <exe 目录>/logs；文件 approved-audit.log。
// 与平台 bq_event（approval_decided/remediation_executed）、CaseStep.ReportJSON
// 构成三层审计中的工具进程层。
package askops

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// approvedAuditRecord 单条变更面审计记录。
type approvedAuditRecord struct {
	TS         string   `json:"ts"` // RFC3339 UTC
	Host       string   `json:"host"`
	ApprovalID string   `json:"approval_id"`
	Commands   []string `json:"commands"`
	ExitCode   *int     `json:"exit_code"` // 单命令路径的退出码；批量/拒绝路径为 null
	Error      string   `json:"error"`     // 拒绝/失败原因；成功为空串
}

// approvedAuditDir 落盘目录：env AIOPS_AUDIT_DIR 覆盖；否则 <exe 目录>/logs。
func approvedAuditDir() string {
	if d := os.Getenv("AIOPS_AUDIT_DIR"); d != "" {
		return d
	}
	if exe, err := os.Executable(); err == nil {
		return filepath.Join(filepath.Dir(exe), "logs")
	}
	return "logs"
}

// auditApproved 追加一条变更面审计（IO 失败记日志不中断业务）。
func auditApproved(host string, cmds []string, approvalID string, exitCode *int, errMsg string) {
	dir := approvedAuditDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("approved-audit: mkdir %s: %v", dir, err)
		return
	}
	path := filepath.Join(dir, "approved-audit.log")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		log.Printf("approved-audit: open %s: %v", path, err)
		return
	}
	defer func() { _ = f.Close() }()
	rec := approvedAuditRecord{
		TS:   approvedNowFn().UTC().Format("2006-01-02T15:04:05Z07:00"),
		Host: host, ApprovalID: approvalID, Commands: cmds,
		ExitCode: exitCode, Error: errMsg,
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(rec)
	if _, err := f.WriteString(strings.TrimSuffix(buf.String(), "\n") + "\n"); err != nil {
		log.Printf("approved-audit: write %s: %v", path, err)
	}
}
