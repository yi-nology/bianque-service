//go:build ssh_integration

// 实弹集成测试（默认不跑，CI 不会误触发）：需要
//
//	go test -tags ssh_integration ./sshx/
//
// 且设置 AIOPS_SSH_TEST_HOST（如 ubuntu-lab 容器，ssh -p 2223）。
package sshx

import (
	"os"
	"strings"
	"testing"
)

// TestSSHIntegrationRunSingle 真实 sshd 上单命令执行：stdout/stderr 分离、
// rc 语义、远端 shell 语义（$HOME 展开）。
func TestSSHIntegrationRunSingle(t *testing.T) {
	host := os.Getenv("AIOPS_SSH_TEST_HOST")
	if host == "" {
		t.Skip("需要 AIOPS_SSH_TEST_HOST（实弹目标，如 ubuntu-lab）")
	}
	conn, err := Dial(host, 15)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	out, errOut, rc, err := conn.RunSingle(host, "uname -a", 15, true)
	if err != nil || rc != 0 {
		t.Fatalf("= (%q, %q, %d, %v)", out, errOut, rc, err)
	}
	if !strings.Contains(out, "Linux") {
		t.Fatalf("uname 输出应含 Linux: %q", out)
	}

	out, errOut, rc, err = conn.RunSingle(host, "echo err-line 1>&2; exit 3", 15, true)
	if err != nil {
		t.Fatalf("rc!=0 不应是错误: %v", err)
	}
	if rc != 3 || strings.TrimSpace(errOut) != "err-line" {
		t.Fatalf("= (rc=%d, stderr=%q), want (3, err-line)", rc, errOut)
	}

	// shell 语义：命令字符串经远端 shell 展开
	out, _, _, err = conn.RunSingle(host, "echo $HOME", 15, true)
	if err != nil || !strings.HasPrefix(out, "/") {
		t.Fatalf("shell 展开异常: (%q, %v)", out, err)
	}
}
