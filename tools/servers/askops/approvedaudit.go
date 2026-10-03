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
	"strings"

	"git.enjoye.top/enjoydream/bianque/tools/auditlog"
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

// auditApproved 追加一条变更面审计：落盘骨架单源 tools/auditlog（目录解析/建
// 目录/追加写/失败不中断）；行渲染留本包（标准编码器，字段面向审批回联）。
func auditApproved(host string, cmds []string, approvalID string, exitCode *int, errMsg string) {
	rec := approvedAuditRecord{
		TS:   approvedNowFn().UTC().Format("2006-01-02T15:04:05Z07:00"),
		Host: host, ApprovalID: approvalID, Commands: cmds,
		ExitCode: exitCode, Error: errMsg,
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(rec)
	auditlog.Append("approved-audit", auditlog.Dir(), "approved-audit.log", strings.TrimSuffix(buf.String(), "\n"))
}
