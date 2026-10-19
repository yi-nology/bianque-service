package routecheck

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// goldenPath 仓库内 golden 路由用例集（相对本包目录）。
const goldenPath = "../../engine/scheduler/testdata/golden_routing.yaml"

// capture 捕获 fn 执行期间写到 stdout/stderr 的文本。
func capture(t *testing.T, fn func()) (stdout, stderr string) {
	t.Helper()
	or, ow, err := os.Pipe()
	if err != nil {
		t.Fatalf("建 stdout 管道: %v", err)
	}
	er, ew, err := os.Pipe()
	if err != nil {
		t.Fatalf("建 stderr 管道: %v", err)
	}
	origOut, origErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = ow, ew
	defer func() { os.Stdout, os.Stderr = origOut, origErr }()

	fn()

	_ = ow.Close()
	_ = ew.Close()
	outBytes, err := io.ReadAll(or)
	if err != nil {
		t.Fatalf("读 stdout: %v", err)
	}
	errBytes, err := io.ReadAll(er)
	if err != nil {
		t.Fatalf("读 stderr: %v", err)
	}
	return string(outBytes), string(errBytes)
}

// TestMainGoldenGreen 钉住「Main 返回退出码」的新契约：golden 回归全绿 → 0。
//
// 迁移前是 package main + os.Exit(1)，退出码由进程终止产生；下沉为可导入包后
// 退出码必须由 Main 返回（库包不得自行 os.Exit），族门面（internal/tooling）据此
// 汇总退出码。数据源与 CLI 默认路径同源（内嵌 seed + 同一份 golden 用例集）。
func TestMainGoldenGreen(t *testing.T) {
	var code int
	out, _ := capture(t, func() {
		code = Main([]string{"-golden", goldenPath})
	})
	if code != 0 {
		t.Fatalf("golden 回归全绿应返回 0，实际 %d（输出：%q）", code, out)
	}
	if !strings.Contains(out, "✓ 路由 golden 回归全绿") {
		t.Errorf("输出应含全绿标记，实际：%q", out)
	}
}

// TestMainGoldenMissing 钉住失败路径：golden 用例集读不到 → 返回 1，错误文案逐字
// 不变（原 CLI 的 os.Exit(1) 语义）。
func TestMainGoldenMissing(t *testing.T) {
	var code int
	_, errOut := capture(t, func() {
		code = Main([]string{"-golden", filepath.Join(t.TempDir(), "not-exist.yaml")})
	})
	if code != 1 {
		t.Fatalf("用例集缺失应返回 1，实际 %d", code)
	}
	if !strings.HasPrefix(errOut, "golden 用例读取失败: ") {
		t.Errorf("错误文案应逐字不变，实际：%q", errOut)
	}
}
