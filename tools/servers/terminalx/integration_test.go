//go:build ssh_integration

// 实弹集成测试（默认不跑，CI 不会误触发）：需要
//
//	go test -tags ssh_integration ./internal/terminalx/
//
// 且设置 AIOPS_SSH_TEST_HOST（远程目标）。
package terminalx

import (
	"errors"
	"os"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// TestDispatchIntegrationRemote Dispatch 远端分支全链路：Dial → RunSingle →
// ExecResult；rc!=0 不是错误。
func TestDispatchIntegrationRemote(t *testing.T) {
	host := os.Getenv("AIOPS_SSH_TEST_HOST")
	if host == "" {
		t.Skip("需要 AIOPS_SSH_TEST_HOST（实弹目标）")
	}
	res, err := Dispatch(host, "uname -a", 15, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Stdout, "Linux") || res.ExitCode != 0 {
		t.Fatalf("= %+v", res)
	}

	res, err = Dispatch(host, "exit 5", 15, "")
	if err != nil {
		t.Fatalf("rc!=0 不应是错误: %v", err)
	}
	if res.ExitCode != 5 {
		t.Fatalf("ExitCode = %d, want 5", res.ExitCode)
	}
}

// TestDispatchIntegrationLocal 本地分支（无需实弹目标，随标签一并跑）。
func TestDispatchIntegrationLocal(t *testing.T) {
	res, err := Dispatch("localhost", "echo integration-local", 15, "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(res.Stdout) != "integration-local" || res.ExitCode != 0 {
		t.Fatalf("= %+v", res)
	}
}

// TestSessionsIntegration 真实 SSH 上的会话生命周期：Create → ExecuteIn →
// List → Close。
func TestSessionsIntegration(t *testing.T) {
	host := os.Getenv("AIOPS_SSH_TEST_HOST")
	if host == "" {
		t.Skip("需要 AIOPS_SSH_TEST_HOST（实弹目标）")
	}
	s := DefaultSessions()
	sid, err := s.Create(host)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	res, err := s.ExecuteIn(sid, "echo session-roundtrip", 15)
	if err != nil || strings.TrimSpace(res.Stdout) != "session-roundtrip" {
		t.Fatalf("ExecuteIn = (%+v, %v)", res, err)
	}
	views := s.List()
	found := false
	for _, v := range views {
		if v.SessionID == sid {
			found = true
			if v.Host != host || v.Cwd != "/" {
				t.Fatalf("view = %+v", v)
			}
		}
	}
	if !found {
		t.Fatal("会话应出现在 List")
	}
	if !s.Close(sid) || s.Close(sid) {
		t.Fatal("Close 语义异常")
	}
}

// TestDispatchIntegrationSudoSniff 真实 sshd 上嗅探：命令 5s 嗅探窗口内不退出
// 且输出 sudo 提示 → SUDO_PASSWORD_REQUIRED 分类（不挂满 timeout）。默认嗅探
// 窗口为 5s，本用例预期 ~5s 返回。
func TestDispatchIntegrationSudoSniff(t *testing.T) {
	host := os.Getenv("AIOPS_SSH_TEST_HOST")
	if host == "" {
		t.Skip("需要 AIOPS_SSH_TEST_HOST（实弹目标）")
	}
	_, err := Dispatch(host, "echo '[sudo] password for lab: '; sleep 30", 30, "")
	if !errors.Is(err, sshx.ErrSudoPassword) {
		t.Fatalf("期望 ErrSudoPassword, got %v", err)
	}
}
