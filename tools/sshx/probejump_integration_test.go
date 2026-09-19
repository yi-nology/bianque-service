//go:build ssh_integration

// 跳板感知探测实弹（fake-jump 拓扑，Task 24-fix）：
//
//	fake-jump   = ubuntu-lab 容器（127.0.0.1:2223，root + ~/.ssh/id_rsa）
//	fake-target = 容器内部 IP:22——宿主直连必超时（docker bridge 对宿主不可达），
//	              仅经 fake-jump 的 direct-tcpip 通道可达 = 标准 jump-only 拓扑。
//
// 运行：go test -tags ssh_integration -run TestProbeJumpAwareIntegration ./sshx/
// 需 ubuntu-lab 容器在跑；目标 IP 缺省 172.17.0.2（docker 默认桥），可用
// AIOPS_SSH_JUMP_TARGET（host:port 形态）覆盖。
package sshx

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProbeJumpAwareIntegration(t *testing.T) {
	if os.Getenv("AIOPS_SSH_TEST_HOST") == "" {
		t.Skip("需要 AIOPS_SSH_TEST_HOST（实弹目标，如 ubuntu-lab）")
	}
	jumpAddr := "127.0.0.1:2223"
	if nc, err := net.DialTimeout("tcp", jumpAddr, 3*time.Second); err != nil {
		t.Skipf("跳板（%s）不可达，容器未起？: %v", jumpAddr, err)
	} else {
		_ = nc.Close()
	}
	target := os.Getenv("AIOPS_SSH_JUMP_TARGET")
	if target == "" {
		target = "172.17.0.2:22"
	}
	tp := strings.LastIndex(target, ":")
	if tp < 0 {
		t.Fatalf("AIOPS_SSH_JUMP_TARGET 需 host:port 形态: %q", target)
	}
	tHost, tPort := target[:tp], target[tp+1:]

	// 临时 ssh_config 目录（等价 Task 24 手工拓扑），隔离 known_hosts 不污染用户文件
	confDir := t.TempDir()
	conf := "Host fake-jump\n" +
		"  HostName 127.0.0.1\n  Port 2223\n  User root\n" +
		"Host fake-target\n" +
		"  HostName " + tHost + "\n  Port " + tPort + "\n  User root\n" +
		"  ProxyJump fake-jump\n" +
		"Host fake-deadjump\n  HostName 127.0.0.1\n  Port 1\n" +
		"Host fake-target2\n  HostName " + tHost + "\n  Port " + tPort + "\n  User root\n" +
		"  ProxyJump fake-deadjump\n"
	if err := os.WriteFile(filepath.Join(confDir, "test.conf"), []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BQ_SSH_CONFIG_DIR", confDir)
	t.Setenv("AIOPS_SSH_KNOWN_HOSTS", filepath.Join(t.TempDir(), "known_hosts"))
	t.Setenv("AIOPS_SSH_STRICT_HOST_KEY", "")

	t.Run("direct-tcpip通道探活成功", func(t *testing.T) {
		if err := ProbeJumpAware("fake-target", 5); err != nil {
			t.Fatalf("jump-only 目标应可达（通道探活）: %v", err)
		}
	})

	t.Run("纯TCP路径保持不感知跳板", func(t *testing.T) {
		// terminal/security/scriptx 共用的 ProbeReason：直连必败（对照，钉住行为分区）
		if reason := ProbeReason("fake-target"); reason == "" {
			t.Fatal("纯 TCP 探测对 jump-only 目标应不可达（行为分区保持）")
		}
	})

	t.Run("通道失败回退ssh子进程rc255", func(t *testing.T) {
		// dead-jump（127.0.0.1:1）→ 通道探活失败 → BatchMode ssh 子进程回退。
		// ssh CLI 读不到临时 conf（Python 同源：无 -F 参数），别名解析失败 rc=255。
		start := time.Now()
		err := ProbeJumpAware("fake-target2", 5)
		if err == nil {
			t.Fatal("死跳板应不可达")
		}
		if !strings.HasPrefix(err.Error(), "host fake-target2 经跳板探测失败: rc=255 ") {
			t.Fatalf("应走子进程回退 rc=255 串: %q", err.Error())
		}
		if elapsed := time.Since(start); elapsed > 20*time.Second {
			t.Fatalf("回退链路耗时异常: %v", elapsed)
		}
	})
}
