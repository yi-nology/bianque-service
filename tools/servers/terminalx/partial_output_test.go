// 超时部分输出透传的钉点测试（2026-10-02 安全批）：Dispatch/池执行器把
// RunSingle 超时带回的部分 stdout/stderr 透传，execAndLog 的
// EXECUTION_TIMEOUT 分支把已收输出拼进错误消息——不再只见超时码盲猜。
package terminalx

import (
	"fmt"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

func TestExecAndLogTimeoutCarriesPartial(t *testing.T) {
	withCheckHostFn(t, func(string) error { return nil })
	withDispatch(t, ExecResult{Stdout: "load average: 2.1\n", Stderr: "some stderr"},
		fmt.Errorf("SSH exec to h failed: %w", sshx.ErrExecTimeout))
	got := execAndLog("h", "shell_execute", "run", "vmstat 1 60", 5, "", false)
	if !strings.Contains(got, result.CodeExecutionTimeout) {
		t.Fatalf("应 EXECUTION_TIMEOUT 码: %s", got)
	}
	if !strings.Contains(got, "partial stdout") || !strings.Contains(got, "load average: 2.1") {
		t.Fatalf("部分 stdout 应拼进错误消息: %s", got)
	}
	if !strings.Contains(got, "partial stderr") || !strings.Contains(got, "some stderr") {
		t.Fatalf("部分 stderr 应拼进错误消息: %s", got)
	}
}

func TestExecAndLogTimeoutNoPartialSilent(t *testing.T) {
	withCheckHostFn(t, func(string) error { return nil })
	withDispatch(t, ExecResult{}, fmt.Errorf("SSH exec to h failed: %w", sshx.ErrExecTimeout))
	got := execAndLog("h", "shell_execute", "run", "sleep 99", 5, "", false)
	if !strings.Contains(got, result.CodeExecutionTimeout) {
		t.Fatalf("应 EXECUTION_TIMEOUT 码: %s", got)
	}
	if strings.Contains(got, "partial") {
		t.Fatalf("无部分输出不应出现 partial 块: %s", got)
	}
}

func TestPartialOutputBlock(t *testing.T) {
	if got := partialOutputBlock("", ""); got != "" {
		t.Fatalf("空输出应返回空串: %q", got)
	}
	got := partialOutputBlock("ok", "bad")
	if !strings.Contains(got, "--- partial stderr ---") || !strings.Contains(got, "bad") {
		t.Fatalf("stderr 块缺失: %q", got)
	}
	if !strings.Contains(got, "--- partial stdout ---") || !strings.Contains(got, "ok") {
		t.Fatalf("stdout 块缺失: %q", got)
	}
	// stdout 超长截尾 2KB
	big := strings.Repeat("x", 4096)
	got = partialOutputBlock(big, "")
	if !strings.Contains(got, "…(truncated)") || len(got) > 4096 {
		t.Fatalf("超长 stdout 应截断: len=%d", len(got))
	}
}
