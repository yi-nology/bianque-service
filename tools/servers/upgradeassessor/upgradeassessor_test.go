package upgradeassessor

import (
	"errors"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/tools/legacypath"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
)

// goExtendedSegments Go 侧在 Python 真相源之上做双包族/非麒麟兜底扩展的命令：
// tripwire 降级为「与 Python 共享的段逐字命中」，扩展段（dpkg/apt、麒麟判守卫）不对照。
var goExtendedSegments = map[string][]string{
	"key_packages":  {"rpm -q kernel kylin-release glibc openssl systemd kyupgrade kylin-pkgchecker extuner 2>/dev/null"},
	"package_count": {"rpm -qa 2>/dev/null | wc -l"},
	"activation":    {"ls -la /etc/.kyhwid 2>/dev/null && echo 'kyhwid exists' || echo 'no kyhwid'"},
	"yum_repos":     {"cat /etc/yum.repos.d/*.repo 2>/dev/null || echo 'no repo files'"},
}

// TestCommandTablesVerbatimFromPython 命令串逐字 tripwire：每条 Go 命令必须能在
// upgrade-assessor/tools.py 源码中找到原文（key_packages 类转义同 ask-ops 处理）；
// 双包族扩展命令按 goExtendedSegments 降级为共享段对照。
func TestCommandTablesVerbatimFromPython(t *testing.T) {
	src := string(legacypath.PySource(t, "upgrade-assessor", "tools.py"))
	for _, table := range [][]cmdEntry{hardwareCmds, systemCmds, networkCmds, securityCmds} {
		for _, e := range table {
			if segs, ok := goExtendedSegments[e.Key]; ok {
				for _, seg := range segs {
					if !strings.Contains(src, seg) {
						t.Errorf("key %q 的共享段未在 tools.py 逐字命中:\n  %s", e.Key, seg)
					}
				}
				continue
			}
			py := strings.ReplaceAll(e.Cmd, "\n", "\\n")
			if !strings.Contains(src, py) {
				t.Errorf("key %q 的命令未在 tools.py 逐字命中:\n  %s", e.Key, e.Cmd)
			}
		}
	}
}

// TestRunSelected 表驱动：check_host 失败原样透传 / Dial 失败带 Python 外层外壳。
func TestRunSelected(t *testing.T) {
	restoreHost, restoreExec := checkHostF, execBatchF
	t.Cleanup(func() { checkHostF, execBatchF = restoreHost, restoreExec })

	t.Run("check host failure surfaces verbatim", func(t *testing.T) {
		checkHostF = func(string) error { return errors.New("host bad 为保留/广播/链路本地地址") }
		_, err := runSelected("bad", hardwareCmds)
		if err == nil || err.Error() != "host bad 为保留/广播/链路本地地址" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("dial failure gets python outer shell", func(t *testing.T) {
		checkHostF = func(string) error { return nil }
		execBatchF = func(string, []string, int) ([]string, error) {
			return nil, errors.New("SSH batch to h failed: SSH connect to h 超时/失败（>30s）: boom")
		}
		_, err := runSelected("h", networkCmds)
		if err == nil || !strings.HasPrefix(err.Error(), "SSH batch to h failed: ") {
			t.Fatalf("Dial 错误应带 Python 外层外壳，got %v", err)
		}
	})
}

// TestSystemInventoryTypeDerivation system_type 派生（os_version → server/desktop）。
func TestSystemInventoryTypeDerivation(t *testing.T) {
	restore := execBatchF
	t.Cleanup(func() { execBatchF = restore })
	execBatchF = func(host string, cmds []string, timeout int) ([]string, error) {
		outs := make([]string, len(cmds))
		for i := range outs {
			outs[i] = "sample"
		}
		outs[0] = "Kylin Linux Advanced Server V10" // os_version 位
		return outs, nil
	}
	inv, err := runSelected("localhost", systemCmds)
	if err != nil {
		t.Fatal(err)
	}
	out := deriveSystemType(inv)
	if out["system_type"] != "server" {
		t.Fatalf("system_type = %q, want server", out["system_type"])
	}
	if _, ok := out["disk_free_mb"]; !ok {
		t.Fatal("upgrade-assessor 的 system 表应含 disk_free_mb（与 ask-ops 表的差异化键）")
	}
}

// TestRegister 注册快照：4 工具、描述逐字命中 tools.py、schema host 必填。
func TestRegister(t *testing.T) {
	srv := serverkit.Build("upgrade-assessor", "0.1.0", Register)
	if srv == nil {
		t.Fatal("Build 返回 nil")
	}
	tools := serverkit.Tools("upgrade-assessor")
	if len(tools) != 4 {
		t.Fatalf("注册工具数 = %d, want 4", len(tools))
	}
	src := string(legacypath.PySource(t, "upgrade-assessor", "tools.py"))
	for _, tm := range tools {
		if tm.Name == "" || tm.Desc == "" {
			t.Fatalf("工具 %q 缺 name/desc", tm.Name)
		}
		if !strings.Contains(src, tm.Desc) {
			t.Errorf("%s 描述未在 tools.py 逐字命中:\n  %s", tm.Name, tm.Desc)
		}
	}
}
