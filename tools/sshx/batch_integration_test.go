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

// TestSSHIntegrationBatch 真实 sshd 上拨号 + 批量执行（密钥/known_hosts 全链路）。
func TestSSHIntegrationBatch(t *testing.T) {
	host := os.Getenv("AIOPS_SSH_TEST_HOST")
	if host == "" {
		t.Skip("需要 AIOPS_SSH_TEST_HOST（实弹目标，如 ubuntu-lab）")
	}
	conn, err := Dial(host, 15)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	got, err := conn.Batch(host, []string{"uname -a", "echo hello_batch", "printf no_newline"}, 15, BatchDelim)
	if err != nil {
		t.Fatalf("Batch: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("结果条数 = %d, want 3", len(got))
	}
	if !strings.Contains(got[0], "Linux") {
		t.Fatalf("uname 输出应含 Linux: %q", got[0])
	}
	if strings.TrimSpace(got[1]) != "hello_batch" {
		t.Fatalf("第 2 条 = %q, want hello_batch", got[1])
	}
	if got[2] != "no_newline" {
		t.Fatalf("第 3 条（无尾换行）= %q, want no_newline", got[2])
	}

	// 空命令列表 → nil（Python []）
	if r, err := conn.Batch(host, nil, 5, BatchDelim); r != nil || err != nil {
		t.Fatalf("空批应返回 nil/nil, got %v, %v", r, err)
	}
}
