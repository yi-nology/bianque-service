// license CLI 的退出码面补测（补 pkgcov ratchet 里 license 的 83.6% vs 基线 84.8%）。
//
// license CLI 是部署门禁的退出码面（verify 的 0=有效 / 1=无效 直接决定 CI 红绿），
// 参数面（非法 flag ⇒ 2）同样是契约。这几条判据不依赖真实签名文件即可钉住。
package license

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLicenseCLIVerifyMissingFileIsInvalid(t *testing.T) {
	if code := verifyMain([]string{"-file", filepath.Join(t.TempDir(), "no-such-license.json")}); code != 1 {
		t.Errorf("verify 缺文件退出码 = %d，期望 1（无效）", code)
	}
}

func TestLicenseCLIInvalidFlagReturnsTwo(t *testing.T) {
	if code := verifyMain([]string{"-no-such-flag"}); code != 2 {
		t.Errorf("verify 非法参数退出码 = %d，期望 2", code)
	}
	if code := showMain([]string{"-no-such-flag"}); code != 2 {
		t.Errorf("show 非法参数退出码 = %d，期望 2", code)
	}
}

func TestLicenseCLIShowMissingFileStillReports(t *testing.T) {
	if code := showMain([]string{"-file", filepath.Join(t.TempDir(), "no-such-license.json")}); code != 0 {
		t.Errorf("show 缺文件退出码 = %d，期望 0（打印状态即可）", code)
	}
}

func TestLicenseDefaultFileReadsEnv(t *testing.T) {
	t.Setenv(LicenseFileEnv, "  /tmp/x.json  ")
	if got := defaultFile(); got != "/tmp/x.json" {
		t.Errorf("defaultFile = %q，期望去空白后的 env 值", got)
	}
	t.Setenv(LicenseFileEnv, "")
	if got := defaultFile(); got != "" {
		t.Errorf("defaultFile(env 空) = %q，期望空串", got)
	}
}

func TestLicenseExpandHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("取不到 home 目录: %v", err)
	}
	got := expandHome("~/x.pem")
	if !strings.HasPrefix(got, home) {
		t.Errorf("expandHome = %q，期望以 home %q 开头", got, home)
	}
	if got := expandHome("/abs/path"); got != "/abs/path" {
		t.Errorf("expandHome(绝对路径) = %q，期望原样", got)
	}
}
