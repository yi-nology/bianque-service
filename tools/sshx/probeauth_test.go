package sshx

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// withStagedConf 造一个 staging 目录（BQ_SSH_CONFIG_DIR 指向它）。
func withStagedConf(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		writeConf(t, filepath.Join(dir, name), content)
	}
	withConfigDir(t, dir)
	return dir
}

// TestStagedConfigFor StagedConfigFor 的判据：只在 staging 命中、绝不回落
// ~/.ssh/config；隐式 `Host *` 全局块不算「该主机有条目」。
func TestStagedConfigFor(t *testing.T) {
	t.Run("staging 命中显式条目 → 返回配置", func(t *testing.T) {
		withStagedConf(t, map[string]string{
			"a.conf": "Host web\n  HostName 10.0.0.1\n  User u1\n  Port 2202\n",
		})
		cfg, ok := StagedConfigFor("web")
		if !ok {
			t.Fatal("staging 有显式条目，ok 应为 true")
		}
		want := HostCfg{Hostname: "10.0.0.1", User: "u1", Port: 2202}
		if cfg != want {
			t.Fatalf("cfg = %+v, want %+v", cfg, want)
		}
	})
	t.Run("staging 未设 → 不回落 HOME", func(t *testing.T) {
		home := t.TempDir()
		writeConf(t, filepath.Join(home, ".ssh", "config"), "Host web\n  HostName 9.9.9.9\n  User uhome\n")
		withConfigDir(t, "")
		withHome(t, home)
		if _, ok := StagedConfigFor("web"); ok {
			t.Fatal("staging 未设时不得回落 ~/.ssh/config（会拿别的凭证去测）")
		}
	})
	t.Run("staging 目录为空 → 不回落 HOME", func(t *testing.T) {
		home := t.TempDir()
		writeConf(t, filepath.Join(home, ".ssh", "config"), "Host web\n  HostName 9.9.9.9\n")
		withStagedConf(t, nil)
		withHome(t, home)
		if _, ok := StagedConfigFor("web"); ok {
			t.Fatal("staging 无 *.conf 时不得回落 ~/.ssh/config")
		}
	})
	t.Run("staging 有别的凭证 → 该主机不算命中", func(t *testing.T) {
		withStagedConf(t, map[string]string{
			"a.conf": "Host other\n  HostName 10.0.0.2\n",
		})
		if _, ok := StagedConfigFor("web"); ok {
			t.Fatal("staging 只有别的凭证条目时，web 不应算命中")
		}
	})
	t.Run("仅隐式 Host * 全局块 → 不算该主机有条目", func(t *testing.T) {
		withStagedConf(t, map[string]string{
			"a.conf": "User globaluser\n",
		})
		if _, ok := StagedConfigFor("web"); ok {
			t.Fatal("隐式全局块不携带该主机连接参数，不应算命中")
		}
	})
	t.Run("显式 Host * 块 → 算命中（全局块确实是配置）", func(t *testing.T) {
		withStagedConf(t, map[string]string{
			"a.conf": "Host *\n  User globaluser\n",
		})
		cfg, ok := StagedConfigFor("web")
		if !ok {
			t.Fatal("显式 Host * 块应算命中")
		}
		if cfg.User != "globaluser" {
			t.Fatalf("cfg.User = %q, want globaluser", cfg.User)
		}
	})
	t.Run("staging 源不可读 → 零值不命中", func(t *testing.T) {
		dir := t.TempDir()
		// 建一个名为 *.conf 的目录（读会失败）
		if err := os.Mkdir(filepath.Join(dir, "broken.conf"), 0o755); err != nil {
			t.Fatal(err)
		}
		withConfigDir(t, dir)
		if _, ok := StagedConfigFor("web"); ok {
			t.Fatal("源不可读时应判为未命中")
		}
	})
}

// TestProbeAuth ProbeAuth 的分支：staging 未命中不拨号（连 dial 都不调）；
// 认证失败与连接失败分型；成功即 Authed。
func TestProbeAuth(t *testing.T) {
	t.Run("staging 未命中 → 不拨号、不算认证失败", func(t *testing.T) {
		withConfigDir(t, "")
		called := false
		orig := dialFn
		dialFn = func(string, int) (*Conn, error) {
			called = true
			return nil, errors.New("不该被调用")
		}
		t.Cleanup(func() { dialFn = orig })

		res := ProbeAuth("web", ProbeAuthTimeout)
		if called {
			t.Fatal("staging 未命中时不得拨号（否则就是拿别的凭证去测）")
		}
		if res.Staged || res.Authed {
			t.Fatalf("res = %+v, want staged/authed 均 false", res)
		}
		if !strings.Contains(res.Reason, "staging") {
			t.Fatalf("reason = %q, 应指明 staging 未命中", res.Reason)
		}
	})
	t.Run("认证失败 → 分类为认证失败", func(t *testing.T) {
		withStagedConf(t, map[string]string{"a.conf": "Host web\n  HostName 10.0.0.1\n  User u\n"})
		orig := dialFn
		dialFn = func(string, int) (*Conn, error) {
			return nil, WrapAuth(errors.New("ssh: unable to authenticate, attempted methods [none], no supported methods remain"))
		}
		t.Cleanup(func() { dialFn = orig })

		res := ProbeAuth("web", ProbeAuthTimeout)
		if res.Staged != true || res.Authed {
			t.Fatalf("res = %+v, want staged=true authed=false", res)
		}
		if !strings.Contains(res.Reason, "SSH 认证失败") {
			t.Fatalf("reason = %q, 应分类为认证失败", res.Reason)
		}
	})
	t.Run("连接失败（非认证）→ 分类为连接失败", func(t *testing.T) {
		withStagedConf(t, map[string]string{"a.conf": "Host web\n  HostName 10.0.0.1\n  User u\n"})
		orig := dialFn
		dialFn = func(string, int) (*Conn, error) {
			return nil, errors.New("connection refused")
		}
		t.Cleanup(func() { dialFn = orig })

		res := ProbeAuth("web", ProbeAuthTimeout)
		if res.Staged != true || res.Authed {
			t.Fatalf("res = %+v, want staged=true authed=false", res)
		}
		if !strings.Contains(res.Reason, "SSH 连接失败") {
			t.Fatalf("reason = %q, 应分类为连接失败", res.Reason)
		}
		if strings.Contains(res.Reason, "SSH 认证失败") {
			t.Fatalf("reason = %q, 不得误分类为认证失败", res.Reason)
		}
	})
	t.Run("认证通过 → Authed", func(t *testing.T) {
		withStagedConf(t, map[string]string{"a.conf": "Host web\n  HostName 10.0.0.1\n  User u\n"})
		orig := dialFn
		dialFn = func(string, int) (*Conn, error) { return &Conn{}, nil }
		t.Cleanup(func() { dialFn = orig })

		res := ProbeAuth("web", ProbeAuthTimeout)
		if !res.Staged || !res.Authed || res.Reason != "" {
			t.Fatalf("res = %+v, want staged/authed 均 true 且无 reason", res)
		}
	})
}
