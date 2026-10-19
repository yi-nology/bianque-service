package askops

import (
	"git.enjoye.top/enjoydream/bianque/internal/approvaltoken"

	"encoding/json"
	"fmt"

	"git.enjoye.top/enjoydream/bianque/tools/sshx"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
)

// golden vector：与 docs/contracts/approval-token.md 及主仓 approval_svc 测试
// 三源同构——token 口径漂移在双侧测试编译/运行期暴露。
const (
	goldenSecret   = "bq-golden-secret"
	goldenCmd      = "systemctl restart nginx"
	goldenCmdHash  = "af72e7d42dc52c5e6f1871d2a03807f14cf40683321425bf1388c7d8952928ae"
	goldenApproval = "appr-case7-a1b2"
	goldenBody     = "eyJhcHByb3ZhbF9pZCI6ImFwcHItY2FzZTctYTFiMiIsImNhc2VfaWQiOiJjYXNlNyIsImNtZF9oYXNoIjoiYWY3MmU3ZDQyZGM1MmM1ZTZmMTg3MWQyYTAzODA3ZjE0Y2Y0MDY4MzMyMTQyNWJmMTM4OGM3ZDg5NTI5MjhhZSIsImhvc3QiOiJ3ZWItMSIsIm5vbmNlIjoiZ29sZGVuLW5vbmNlLTEiLCJleHBpcmVzX2F0Ijo0MTAyNDQ0ODAwfQ"
	goldenTokenMAC = "vOUfaIIuFTCzI7ZUUl8XJ9ASRXsw-InOC1dqp3xj-50"
	goldenToken    = goldenBody + "." + goldenTokenMAC
)

func TestCanonicalCmdHashGolden(t *testing.T) {
	if got := approvaltoken.CanonicalCmdHash([]string{goldenCmd}); got != goldenCmdHash {
		t.Fatalf("canonicalCmdHash golden 漂移: %s", got)
	}
	// 规范化：首尾空白剔除后等价。
	if got := approvaltoken.CanonicalCmdHash([]string{"  " + goldenCmd + "\t"}); got != goldenCmdHash {
		t.Fatalf("TrimSpace 规范化失效: %s", got)
	}
	// 多命令 join 口径：逐条 "\n"。
	two := approvaltoken.CanonicalCmdHash([]string{"systemctl restart nginx", "systemctl status nginx"})
	manual := approvaltoken.CanonicalCmdHash([]string{"systemctl restart nginx\nsystemctl status nginx"})
	if two != manual {
		t.Fatalf("多命令 join 口径漂移")
	}
}

func TestMintExecTokenRoundTrip(t *testing.T) {
	resetNonceStore()
	tok, err := mintExecToken(goldenSecret, execTokenPayload{
		ApprovalID: goldenApproval, CaseID: "case7", CmdHash: goldenCmdHash,
		Host: "web-1", Nonce: "rt-1", ExpiresAt: time.Now().Add(time.Hour).Unix(),
	})
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	if _, err := verifyExecToken(goldenSecret, tok, "web-1", goldenApproval, []string{goldenCmd}); err != nil {
		t.Fatalf("verify: %v", err)
	}
}

func TestVerifyExecTokenGolden(t *testing.T) {
	resetNonceStore()
	if _, err := verifyExecToken(goldenSecret, goldenToken, "web-1", goldenApproval, []string{goldenCmd}); err != nil {
		t.Fatalf("golden token 应通过: %v", err)
	}
}

func TestVerifyExecTokenRejections(t *testing.T) {
	resetNonceStore()
	cases := []struct {
		name       string
		secret     string
		token      string
		host       string
		approvalID string
		cmds       []string
		wantSub    string
	}{
		{"空密钥 fail-closed", "", goldenToken, "web-1", goldenApproval, []string{goldenCmd}, "BQ_APPROVAL_SECRET is not configured"},
		{"错误密钥", "wrong-secret", goldenToken, "web-1", goldenApproval, []string{goldenCmd}, "signature"},
		{"格式坏", goldenSecret, "not-a-token", "web-1", goldenApproval, []string{goldenCmd}, "format"},
		{"篡改载荷", goldenSecret, goldenBody + "x." + goldenTokenMAC, "web-1", goldenApproval, []string{goldenCmd}, "signature"},
		{"host 不匹配", goldenSecret, goldenToken, "db-1", goldenApproval, []string{goldenCmd}, "bound to host"},
		{"approval 不匹配", goldenSecret, goldenToken, "web-1", "appr-other", []string{goldenCmd}, "approval_id"},
		{"命令被改写", goldenSecret, goldenToken, "web-1", goldenApproval, []string{"systemctl restart httpd"}, "cmd_hash mismatch"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := verifyExecToken(tc.secret, tc.token, tc.host, tc.approvalID, tc.cmds)
			if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("want 错误含 %q, got %v", tc.wantSub, err)
			}
		})
	}
}

func TestVerifyExecTokenExpiry(t *testing.T) {
	resetNonceStore()
	prev := approvedNowFn
	defer func() { approvedNowFn = prev }()
	approvedNowFn = func() time.Time { return time.Unix(4102444801, 0) } // golden 过期之后
	if _, err := verifyExecToken(goldenSecret, goldenToken, "web-1", goldenApproval, []string{goldenCmd}); err == nil ||
		!strings.Contains(err.Error(), "expired") {
		t.Fatalf("过期应拒, got %v", err)
	}
}

func TestVerifyExecTokenNonceReplay(t *testing.T) {
	resetNonceStore()
	tok, err := mintExecToken(goldenSecret, execTokenPayload{
		ApprovalID: "a1", CmdHash: goldenCmdHash, Host: "h", Nonce: "replay-1",
		ExpiresAt: time.Now().Add(time.Hour).Unix(),
	})
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	if _, err := verifyExecToken(goldenSecret, tok, "h", "a1", []string{goldenCmd}); err != nil {
		t.Fatalf("首次应过: %v", err)
	}
	if _, err := verifyExecToken(goldenSecret, tok, "h", "a1", []string{goldenCmd}); err == nil ||
		!strings.Contains(err.Error(), "replay") {
		t.Fatalf("重放应拒, got %v", err)
	}
}

func TestApprovedStructuralReject(t *testing.T) {
	reject := map[string]string{
		"foo $(rm -rf /tmp/x)": "command substitution",
		"echo `whoami`":        "backtick",
		"echo \"$(id)\"":       "command substitution",
		"foo\nbar":             "control character",
		"echo 'unterminated":   "unterminated quote",
		"echo x \\":            "trailing backslash",
		"echo \"`id`\"":        "backtick",
	}
	for cmd, want := range reject {
		if msg := approvedStructuralReject(cmd); msg == "" {
			t.Errorf("approvedStructuralReject(%q) 应拒绝（%s）", cmd, want)
		}
	}
	// 放行面：管道/重定向/分号/&& 是审批文本合法组成（cmd_hash 绑定原文）。
	allow := []string{
		"echo 'net.core.somaxconn = 4096' > /etc/sysctl.d/99-bq-tune.conf",
		"systemctl restart nginx && systemctl is-active nginx",
		"psql -c 'SELECT 1' | grep -c 1",
		"echo 'a|b&c' 文本字面量",
		"grep 'foo $(literal' notes.txt", // 单引号内 $() 是字面量
	}
	for _, cmd := range allow {
		if msg := approvedStructuralReject(cmd); msg != "" {
			t.Errorf("approvedStructuralReject(%q) 应放行, got %q", cmd, msg)
		}
	}
	// 分号/&& 是审批文本的合法组合（cmd_hash 绑定原文，无白名单可逃逸）。
	if msg := approvedStructuralReject("echo hi; rm x"); msg != "" {
		t.Errorf("分号在变更面应放行, got %q", msg)
	}
}

func TestApprovedBlacklist(t *testing.T) {
	deny := []string{
		"rm -rf /",
		"rm -fr /",
		"rm -rf /*",
		"mkfs.ext4 /dev/sdb1",
		"dd if=/dev/zero of=/dev/sda",
		"wipefs -a /dev/sdb",
		"blkdiscard /dev/nvme0n1",
		":(){ :|:& };:",
		"chmod -R 777 /",
		"some.sh > /dev/sda",
	}
	for _, cmd := range deny {
		if approvedBlacklisted(cmd) == "" {
			t.Errorf("approvedBlacklisted(%q) 应拒绝", cmd)
		}
	}
	// 合法变更动作不进灾难黑名单（属审批语义）。
	allow := []string{
		goldenCmd,
		"systemctl stop nginx",
		"kill -TERM 12345",
		"yum install -y htop",
		"echo 'vm.swappiness=10' > /etc/sysctl.d/99-bq-tune.conf",
		"rm -rf /var/log/bq-stale-cache",
	}
	for _, cmd := range allow {
		if msg := approvedBlacklisted(cmd); msg != "" {
			t.Errorf("approvedBlacklisted(%q) 应放行, got %s", cmd, msg)
		}
	}
}

// withExecApprovedSingle 注入假变更执行器（记录脚本串）。
func withExecApprovedSingle(t *testing.T, out string, err error) *string {
	t.Helper()
	got := new(string)
	prev := execApprovedSingleFn
	execApprovedSingleFn = func(_, script string, _, _ int) (string, error) {
		*got = script
		return out, err
	}
	t.Cleanup(func() { execApprovedSingleFn = prev })
	return got
}

func goldenEnv(t *testing.T) {
	t.Helper()
	prev, had := os.LookupEnv(approvalSecretEnv)
	if err := os.Setenv(approvalSecretEnv, goldenSecret); err != nil {
		t.Fatalf("setenv: %v", err)
	}
	t.Cleanup(func() {
		if had {
			_ = os.Setenv(approvalSecretEnv, prev)
		} else {
			_ = os.Unsetenv(approvalSecretEnv)
		}
	})
}

func TestApprovedHandlerSuccess(t *testing.T) {
	resetNonceStore()
	goldenEnv(t)
	got := withExecApprovedSingle(t, "redirecting...\n\n__BQ_RC_0\n", nil)
	text, isErr := callTool(t, approvedHandler(), map[string]any{
		"host": "web-1", "command": goldenCmd,
		"approval_id": goldenApproval, "token": goldenToken,
	})
	if isErr {
		t.Fatalf("应非 isError: %s", text)
	}
	var p runApprovedPayload
	if err := json.Unmarshal([]byte(text), &p); err != nil {
		t.Fatalf("形态不符: %v\n%s", err, text)
	}
	if p.Command != goldenCmd || p.ApprovalID != goldenApproval || p.Output != "redirecting..." {
		t.Fatalf("payload 不符: %+v", p)
	}
	if p.ExitCode == nil || *p.ExitCode != 0 || p.TimedOut {
		t.Fatalf("exit/超时不符: %+v", p)
	}
	if !strings.Contains(*got, "systemctl restart nginx") || !strings.Contains(*got, rcMarker) {
		t.Fatalf("执行脚本形态不符: %q", *got)
	}
}

func TestApprovedHandlerNoTokenRejected(t *testing.T) {
	resetNonceStore()
	goldenEnv(t)
	text, isErr := callTool(t, approvedHandler(), map[string]any{
		"host": "web-1", "command": goldenCmd, "approval_id": goldenApproval, "token": "garbage",
	})
	if isErr {
		t.Fatalf("schema 违约才是 isError, got %s", text)
	}
	if !strings.Contains(text, "approval") {
		t.Fatalf("拒绝文案应指路审批流: %s", text)
	}
}

func TestApprovedHandlerNoSecretFailClosed(t *testing.T) {
	resetNonceStore()
	prev, had := os.LookupEnv(approvalSecretEnv)
	_ = os.Unsetenv(approvalSecretEnv)
	t.Cleanup(func() {
		if had {
			_ = os.Setenv(approvalSecretEnv, prev)
		}
	})
	text, _ := callTool(t, approvedHandler(), map[string]any{
		"host": "web-1", "command": goldenCmd, "approval_id": goldenApproval, "token": goldenToken,
	})
	if !strings.Contains(text, "BQ_APPROVAL_SECRET") {
		t.Fatalf("缺密钥应 fail-closed 并提示 env: %s", text)
	}
}

func TestApprovedHandlerBlacklistedEvenWithToken(t *testing.T) {
	resetNonceStore()
	goldenEnv(t)
	cmd := "rm -rf /"
	tok, err := mintExecToken(goldenSecret, execTokenPayload{
		ApprovalID: "a2", CmdHash: approvaltoken.CanonicalCmdHash([]string{cmd}), Host: "web-1",
		Nonce: "bl-1", ExpiresAt: time.Now().Add(time.Hour).Unix(),
	})
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	text, _ := callTool(t, approvedHandler(), map[string]any{
		"host": "web-1", "command": cmd, "approval_id": "a2", "token": tok,
	})
	if !strings.Contains(text, "catastrophic") {
		t.Fatalf("灾难命令应恒拒: %s", text)
	}
}

func TestApprovedHandlerTimeoutPartialOutput(t *testing.T) {
	resetNonceStore()
	goldenEnv(t)
	withExecApprovedSingle(t, "partial line\n", fmt.Errorf("SSH batch to web-1 failed: %w", sshx.ErrExecTimeout))
	text, isErr := callTool(t, approvedHandler(), map[string]any{
		"host": "web-1", "command": goldenCmd,
		"approval_id": goldenApproval, "token": goldenToken,
	})
	if isErr {
		t.Fatalf("超时部分输出不应 isError: %s", text)
	}
	var p runApprovedPayload
	if err := json.Unmarshal([]byte(text), &p); err != nil {
		t.Fatalf("形态不符: %v\n%s", err, text)
	}
	if !p.TimedOut || p.Output != "partial line\n" { // 尾换行保留（readonly 超时路径同口径）
		t.Fatalf("timed_out 部分输出不符: %+v", p)
	}
}

func TestApprovedBatchHandler(t *testing.T) {
	resetNonceStore()
	goldenEnv(t)
	cmds := []string{"systemctl restart nginx", "systemctl is-active nginx"}
	tok, err := mintExecToken(goldenSecret, execTokenPayload{
		ApprovalID: "a77", CmdHash: approvaltoken.CanonicalCmdHash(cmds), Host: "web-1",
		Nonce: "batch-1", ExpiresAt: time.Now().Add(time.Hour).Unix(),
	})
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	prev := execApprovedMultiFn
	execApprovedMultiFn = func(_ string, scripts []string, _, _ int) ([]string, error) {
		if len(scripts) != 2 {
			t.Fatalf("批脚本数不符: %d", len(scripts))
		}
		return []string{"ok\n\n__BQ_RC_0\n", "active\n\n__BQ_RC_0\n"}, nil
	}
	t.Cleanup(func() { execApprovedMultiFn = prev })

	text, isErr := callTool(t, approvedBatchHandler(), map[string]any{
		"host":        "web-1",
		"commands":    []any{"systemctl restart nginx", "systemctl is-active nginx"},
		"approval_id": "a77", "token": tok,
	})
	if isErr {
		t.Fatalf("应非 isError: %s", text)
	}
	var p struct {
		Results []runApprovedPayload `json:"results"`
	}
	if err := json.Unmarshal([]byte(text), &p); err != nil || len(p.Results) != 2 {
		t.Fatalf("results 形态不符: %v\n%s", err, text)
	}
	if p.Results[1].Output != "active" || p.Results[1].ExitCode == nil || *p.Results[1].ExitCode != 0 {
		t.Fatalf("第二条结果不符: %+v", p.Results[1])
	}
	// 部分改写后 cmd_hash 不匹配：整批拒绝。
	resetNonceStore()
	text2, _ := callTool(t, approvedBatchHandler(), map[string]any{
		"host":        "web-1",
		"commands":    []any{"systemctl restart nginx", "systemctl is-active httpd"},
		"approval_id": "a77", "token": tok,
	})
	if !strings.Contains(text2, "cmd_hash mismatch") {
		t.Fatalf("改写应拒: %s", text2)
	}
}

func TestReadApprovalIDForms(t *testing.T) {
	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]any{"approval_id": "appr-x-1"}
	if id, err := readApprovalID(req); err != nil || id != "appr-x-1" {
		t.Fatalf("字符串形态: %q %v", id, err)
	}
	req.Params.Arguments = map[string]any{"approval_id": float64(42)}
	if id, err := readApprovalID(req); err != nil || id != "42" {
		t.Fatalf("数字形态: %q %v", id, err)
	}
	req.Params.Arguments = map[string]any{}
	if _, err := readApprovalID(req); err == nil {
		t.Fatalf("缺失应拒")
	}
}
