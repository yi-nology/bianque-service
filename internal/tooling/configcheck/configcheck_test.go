package configcheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeCfg 写一份临时配置文件并返回路径。
func writeCfg(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config-test.yaml")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestMainExitCodePassed 合法配置 → 退出码 0。
func TestMainExitCodePassed(t *testing.T) {
	p := writeCfg(t, "mode: standalone\nstorage:\n  mode: sqlite\n")
	if code := Main([]string{"-file", p}); code != 0 {
		t.Fatalf("合法配置应退出 0，实得 %d", code)
	}
}

// TestMainExitCodeFailed 未知键 → 退出码 1（预检脚本靠退出码判断，不靠人眼看输出）。
func TestMainExitCodeFailed(t *testing.T) {
	p := writeCfg(t, "mode: standalone\nbogus_key: 1\n")
	if code := Main([]string{"-file", p}); code != 1 {
		t.Fatalf("不兼容配置应退出 1，实得 %d", code)
	}
}

// TestMainUsageError 参数错误 → 退出码 2（与「校验未通过」区分开）。
func TestMainUsageError(t *testing.T) {
	if code := Main([]string{"-nosuchflag"}); code != 2 {
		t.Fatalf("未知参数应退出 2，实得 %d", code)
	}
}

// TestMainMissingFile 文件不存在 → 退出码 1（不是 2：这是「配置不通过」不是用法错）。
func TestMainMissingFile(t *testing.T) {
	if code := Main([]string{"-file", filepath.Join(t.TempDir(), "nope.yaml")}); code != 1 {
		t.Fatalf("文件不存在应退出 1，实得 %d", code)
	}
}

// TestMainEnvMode 走 -env 路径（默认 etc/config-<env>.yaml）。
//
// 形态：运维的惯用形态是 `config-check -env prod`——这条路径必须能走通，
// 且在 etc/ 下没有该文件时报「未通过」而不是崩。
func TestMainEnvMode(t *testing.T) {
	// 仓内 config-local 存在且合法 → 通过。
	if code := Main([]string{"-env", "local"}); code != 0 {
		t.Fatalf("仓内 config-local 应通过，实得 %d", code)
	}
	// 不存在的环境 → 读文件失败 → 判未通过（退出 1），不崩。
	if code := Main([]string{"-env", "no-such-env-xyz"}); code != 1 {
		t.Fatalf("不存在的环境应退出 1，实得 %d", code)
	}
}

// TestMainAllMode -all 检查 etc/ 下全部配置（仓内配置体检）。
func TestMainAllMode(t *testing.T) {
	if code := Main([]string{"-all"}); code != 0 {
		t.Fatalf("仓内全部配置应通过，实得 %d", code)
	}
}

// TestMainQuietMode -quiet 不影响退出码（只影响输出）。
func TestMainQuietMode(t *testing.T) {
	p := writeCfg(t, "mode: standalone\nbogus_key: 1\n")
	if code := Main([]string{"-file", p, "-quiet"}); code != 1 {
		t.Fatalf("quiet 模式仍应退出 1，实得 %d", code)
	}
	if code := Main([]string{"-file", p}); code != 1 {
		t.Fatalf("非 quiet 模式应退出 1，实得 %d", code)
	}
}

// TestConfigPathRule 路径规则与 conf.LoadFrom 一致（etc/config-<env>.yaml）。
func TestConfigPathRule(t *testing.T) {
	got := configPath("prod")
	if !strings.HasSuffix(got, filepath.Join("etc", "config-prod.yaml")) {
		t.Fatalf("路径规则不符: %q", got)
	}
}
