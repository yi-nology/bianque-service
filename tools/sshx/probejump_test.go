package sshx

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// withTempSSHConfig 注入 BQ_SSH_CONFIG_DIR 来源（configDirFn var），落盘 conf
// 内容并返回目录路径。测试结束恢复。
func withTempSSHConfig(t *testing.T, conf string) string {
	t.Helper()
	dir := t.TempDir()
	if conf != "" {
		if err := os.WriteFile(filepath.Join(dir, "test.conf"), []byte(conf), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	prev := configDirFn
	configDirFn = func() string { return dir }
	t.Cleanup(func() { configDirFn = prev })
	return dir
}

// stubChannelHook 注入通道探活钩子并记录调用。
func stubChannelHook(t *testing.T, channelErr error) (called func() bool) {
	t.Helper()
	var calls int
	prev := probeJumpChannelFn
	probeJumpChannelFn = func(HostCfg, string, int) error {
		calls++
		return channelErr
	}
	t.Cleanup(func() { probeJumpChannelFn = prev })
	return func() bool { return calls > 0 }
}

// stubSSHHook 注入子进程探测钩子并记录调用。
func stubSSHHook(t *testing.T, sshErr error) (called func() bool) {
	t.Helper()
	var calls int
	prev := probeJumpSSHFn
	probeJumpSSHFn = func(string, string, float64) error {
		calls++
		return sshErr
	}
	t.Cleanup(func() { probeJumpSSHFn = prev })
	return func() bool { return calls > 0 }
}

const jumpConf = `
Host jumpx
  HostName 127.0.0.1
  Port 2223
  User root
Host jtarget
  HostName 10.0.0.9
  Port 2223
  User root
  ProxyJump jumpx
Host dtarget
  HostName 10.0.0.9
  Port 2223
`

// 无跳板主机：走纯 TCP 分支（ProbeReason 单源），跳板钩子零调用。
func TestProbeJumpAwareDirectBranch(t *testing.T) {
	withTempSSHConfig(t, jumpConf)
	channelCalled, sshCalled := stubChannelHook(t, errors.New("never")), stubSSHHook(t, errors.New("never"))

	probeCalls := 0
	prevProbe := probeFn
	probeFn = func(h string, port int, timeout float64) error {
		probeCalls++
		if h != "10.0.0.9" || port != 2223 {
			t.Fatalf("probeFn 收到 %s:%d, want 10.0.0.9:2223（HostName/Port 覆盖）", h, port)
		}
		return errors.New("connect: connection refused")
	}
	t.Cleanup(func() { probeFn = prevProbe })

	err := ProbeJumpAware("dtarget", 5)
	if err == nil {
		t.Fatal("直连失败应返回错误")
	}
	// 覆盖后 h 进包装串（Python TCP 分支 f-string 同源）
	want := "host 10.0.0.9 不可达: SSH 端口 2223 连接失败 (connect: connection refused)"
	if err.Error() != want {
		t.Fatalf("错误串逐字节\n got %q\nwant %q", err.Error(), want)
	}
	if channelCalled() || sshCalled() {
		t.Fatal("无跳板主机不得触达跳板钩子")
	}
	if probeCalls != 1 {
		t.Fatalf("probeFn 调用次数 = %d, want 1", probeCalls)
	}
}

// 有跳板 + 通道探活成功：可达，ssh 子进程与纯 TCP 零调用。
func TestProbeJumpAwareChannelSuccess(t *testing.T) {
	withTempSSHConfig(t, jumpConf)
	channelCalled, sshCalled := stubChannelHook(t, nil), stubSSHHook(t, errors.New("never"))
	prevProbe := probeFn
	probeFn = func(string, int, float64) error { return errors.New("never") }
	t.Cleanup(func() { probeFn = prevProbe })

	if err := ProbeJumpAware("jtarget", 5); err != nil {
		t.Fatalf("通道探活成功应可达: %v", err)
	}
	if !channelCalled() {
		t.Fatal("应走通道探活")
	}
	if sshCalled() {
		t.Fatal("通道成功不得回退子进程")
	}
}

// 通道失败 → 回退子进程成功：可达（错误串只来自子进程路径）。
func TestProbeJumpAwareFallbackSuccess(t *testing.T) {
	withTempSSHConfig(t, jumpConf)
	channelCalled, sshCalled := stubChannelHook(t, errors.New("jump down")), stubSSHHook(t, nil)

	if err := ProbeJumpAware("jtarget", 5); err != nil {
		t.Fatalf("子进程回退成功应可达: %v", err)
	}
	if !channelCalled() || !sshCalled() {
		t.Fatal("应先通道后子进程各一次")
	}
}

// 编排钉点：通道失败且子进程失败时，冒泡的是子进程错误串
// （Python except: pass 吞掉通道异常，错误串只来自子进程路径）。
func TestProbeJumpPrefersSSHErrString(t *testing.T) {
	withTempSSHConfig(t, jumpConf)
	_ = stubChannelHook(t, errors.New("channel boom"))
	sshErr := errors.New("host jtarget 经跳板探测失败: rc=255 no")
	_ = stubSSHHook(t, sshErr)

	err := ProbeJumpAware("jtarget", 5)
	if err == nil || err.Error() != sshErr.Error() {
		t.Fatalf("应冒泡子进程错误串, got %v", err)
	}
}

// 子进程探测（真实 exec）：rc!=0 → 错误串逐字节（rc + stderr）。
func TestProbeJumpSSHRCErrString(t *testing.T) {
	binDir := t.TempDir()
	script := "#!/bin/sh\necho 'ssh: connect to host 10.0.0.9 port 22: Connection refused' >&2\nexit 3\n"
	if err := os.WriteFile(filepath.Join(binDir, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	err := probeJumpSSHFn("jumpx", "jtarget", 5)
	if err == nil {
		t.Fatal("rc!=0 应返回错误")
	}
	want := "host jtarget 经跳板探测失败: rc=3 ssh: connect to host 10.0.0.9 port 22: Connection refused\n"
	if err.Error() != want {
		t.Fatalf("错误串逐字节\n got %q\nwant %q", err.Error(), want)
	}
}

// stderr 超 150 字符截断（Python [:150] 字符切片语义）。
func TestProbeJumpSSHStderrTruncated(t *testing.T) {
	binDir := t.TempDir()
	script := "#!/bin/sh\nprintf '%200s' x >&2\nexit 255\n"
	if err := os.WriteFile(filepath.Join(binDir, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	err := probeJumpSSHFn("jumpx", "jtarget", 5)
	if err == nil {
		t.Fatal("rc!=0 应返回错误")
	}
	prefix := "host jtarget 经跳板探测失败: rc=255 "
	got := err.Error()
	if !strings.HasPrefix(got, prefix) {
		t.Fatalf("错误串前缀不符: %q", got)
	}
	if n := len([]rune(got)) - len([]rune(prefix)); n != 150 {
		t.Fatalf("stderr 截断后 %d 字符, want 150", n)
	}
}

// 子进程超时（假 ssh 睡眠超过 timeout+5）：异常分支。
func TestProbeJumpSSHTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("short 模式跳过真实睡眠用例")
	}
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "ssh"), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	start := time.Now()
	err := probeJumpSSHFn("jumpx", "jtarget", 5) // 子进程预算 10s
	if err == nil {
		t.Fatal("超时应返回错误")
	}
	if elapsed := time.Since(start); elapsed > 15*time.Second {
		t.Fatalf("超时未按 timeout+5 生效（耗时 %v）", elapsed)
	}
	if !strings.HasPrefix(err.Error(), "host jtarget 经跳板探测异常: ") {
		t.Fatalf("应走异常分支: %q", err.Error())
	}
}

// ssh 不存在（PATH 空）：Python subprocess FileNotFoundError → 异常分支。
func TestProbeJumpSSHMissing(t *testing.T) {
	t.Setenv("PATH", "/nonexistent-ssh-lookup-dir")

	err := probeJumpSSHFn("jumpx", "jtarget", 5)
	if err == nil {
		t.Fatal("ssh 缺失应返回错误")
	}
	if !strings.HasPrefix(err.Error(), "host jtarget 经跳板探测异常: ") {
		t.Fatalf("应走异常分支: %q", err.Error())
	}
}

// ProxyJump 带 user@：跳板别名剥 user 前缀（jumpAliasOf 复用），通道目标
// 用 HostName 覆盖 + Port 覆盖（Python cfg.get("hostname")/int(cfg.get("port"))）。
func TestProbeJumpChannelTargetAndAlias(t *testing.T) {
	conf := `
Host bridge
  HostName 127.0.0.1
  Port 2223
Host t2
  HostName 192.168.77.9
  Port 2200
  ProxyJump ops@bridge
`
	withTempSSHConfig(t, conf)
	var gotAlias string
	var gotTarget string
	var gotPort int
	prev := probeJumpChannelFn
	probeJumpChannelFn = func(cfg HostCfg, target string, port int) error {
		gotAlias = jumpAliasOf(cfg.ProxyJump)
		gotTarget, gotPort = target, port
		return nil
	}
	t.Cleanup(func() { probeJumpChannelFn = prev })

	if err := ProbeJumpAware("t2", 5); err != nil {
		t.Fatalf("应可达: %v", err)
	}
	if gotAlias != "bridge" || gotTarget != "192.168.77.9" || gotPort != 2200 {
		t.Fatalf("alias/target/port = %q/%q/%d, want bridge/192.168.77.9/2200", gotAlias, gotTarget, gotPort)
	}
}
