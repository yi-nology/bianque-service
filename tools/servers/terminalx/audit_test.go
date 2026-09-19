package terminalx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// withAuditClock 注入审计时钟（Python datetime.now(timezone.utc) 等价源）。
func withAuditClock(t *testing.T, ts time.Time) {
	t.Helper()
	orig := auditNow
	auditNow = func() time.Time { return ts }
	t.Cleanup(func() { auditNow = orig })
}

// --- 审计日志 golden（JSONL 字段序/分隔符与 Python json.dumps 逐字节对齐） ---

// 移植真相源：terminal-assistant/audit.py:14-38（log_operation：字段
// ts/host/tool/command/exit_code/confirmed/session_id[/error_code]，error_code
// 仅在非空时出现，session_id 无值 → null，ensure_ascii=False，UTF-8 追加写）。
func TestAuditGolden(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AIOPS_AUDIT_DIR", dir)
	withAuditClock(t, time.Date(2026, 9, 13, 8, 0, 0, 123456000, time.UTC))

	rc := 0
	Audit(AuditOp{Host: "web1", Tool: "shell_execute", Command: "uptime", ExitCode: &rc, Confirmed: true})
	data, err := os.ReadFile(filepath.Join(dir, "audit.log"))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"ts": "2026-09-13T08:00:00.123456+00:00", "host": "web1", "tool": "shell_execute", ` +
		`"command": "uptime", "exit_code": 0, "confirmed": true, "session_id": null}` + "\n"
	if string(data) != want {
		t.Fatalf("= %q\nwant %q", data, want)
	}
}

func TestAuditGoldenErrorBranch(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AIOPS_AUDIT_DIR", dir)
	withAuditClock(t, time.Date(2026, 9, 13, 8, 0, 1, 0, time.UTC))

	// 错误分支：exit_code=nil → null；session_id 有值；error_code 追加在尾部；
	// 微秒为 0 时 isoformat 无小数部分
	Audit(AuditOp{Host: "web2", Tool: "ssh_execute", Command: "echo 你好", Confirmed: false,
		SessionID: "abc123def456", ErrorCode: "EXECUTION_TIMEOUT"})
	data, err := os.ReadFile(filepath.Join(dir, "audit.log"))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"ts": "2026-09-13T08:00:01+00:00", "host": "web2", "tool": "ssh_execute", ` +
		`"command": "echo 你好", "exit_code": null, "confirmed": false, "session_id": "abc123def456", ` +
		`"error_code": "EXECUTION_TIMEOUT"}` + "\n"
	if string(data) != want {
		t.Fatalf("= %q\nwant %q", data, want)
	}
}

func TestAuditGoldenHTMLRaw(t *testing.T) {
	// ensure_ascii=False 语义：命令中的 < > & 与中文原样保留（json.Encoder
	// 默认会转义 HTML 字符，须关掉）
	dir := t.TempDir()
	t.Setenv("AIOPS_AUDIT_DIR", dir)
	withAuditClock(t, time.Date(2026, 9, 13, 8, 0, 2, 0, time.UTC))

	Audit(AuditOp{Host: "h", Tool: "shell_execute", Command: `grep "a<b>&c" 你好`, Confirmed: false})
	data, err := os.ReadFile(filepath.Join(dir, "audit.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"command": "grep \"a<b>&c\" 你好"`) {
		t.Fatalf("HTML 字符与 UTF-8 应原样保留: %q", data)
	}
}

// --- 目录创建（audit.py makedirs 语义） ---

func TestAuditCreatesDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "logs")
	t.Setenv("AIOPS_AUDIT_DIR", dir)
	withAuditClock(t, time.Date(2026, 9, 13, 8, 0, 3, 0, time.UTC))

	Audit(AuditOp{Host: "h", Tool: "shell_execute", Command: "ls", Confirmed: false})
	if _, err := os.Stat(filepath.Join(dir, "audit.log")); err != nil {
		t.Fatalf("写前应递归建目录: %v", err)
	}

	// 追加语义：第二条不覆盖
	Audit(AuditOp{Host: "h2", Tool: "ssh_execute", Command: "id", Confirmed: false})
	data, err := os.ReadFile(filepath.Join(dir, "audit.log"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(data), "\n"); got != 2 {
		t.Fatalf("行数 = %d, want 2（JSONL 追加）", got)
	}
}
