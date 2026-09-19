// Package legacypath 服务于测试：定位 Python 真相源基线仓（Python 时代实现，
// 退场后仅作对拍基准）。Go 实现迁入 bianque-tools 后，若干 tripwire 测试仍需
// 对照 Python 源码（命令表/docstring/路径校验表），本包统一解析其根目录。
//
// 解析顺序：环境变量 AIOPS_LEGACY_HOME → monorepo 随仓基线
// （tools/aiops-tools，2026-09-19 并入主仓后为缺省，保证 fresh clone 对拍可用）
// → 旧布局（与 legacypath 上两级同级的 aiops-tools，独立仓时代）。
package legacypath

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Home 返回 Python 基线仓根目录（绝对路径）。
func Home(t testing.TB) string {
	t.Helper()
	if v := os.Getenv("AIOPS_LEGACY_HOME"); v != "" {
		abs, err := filepath.Abs(v)
		if err != nil {
			t.Fatalf("AIOPS_LEGACY_HOME 非法: %v", err)
		}
		return abs
	}
	_, file, _, _ := runtime.Caller(0) // <home>/legacypath/legacypath.go
	dir := filepath.Dir(file)
	// monorepo（tools/aiops-tools 随仓）优先，独立仓旧布局（同级 aiops-tools）兜底。
	for _, cand := range []string{
		filepath.Join(dir, "..", "aiops-tools"),
		filepath.Join(dir, "..", "..", "aiops-tools"),
	} {
		abs, err := filepath.Abs(cand)
		if err != nil {
			continue
		}
		if st, err := os.Stat(abs); err == nil && st.IsDir() {
			return abs
		}
	}
	t.Fatal("未找到 Python 基线仓 aiops-tools（缺 tools/aiops-tools 随仓基线，或设 AIOPS_LEGACY_HOME）")
	return ""
}

// PySource 读取基线仓内相对路径的 Python 真相源文件（如 "ask-ops", "tools.py"）。
func PySource(t testing.TB, elems ...string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(append([]string{Home(t)}, elems...)...))
	if err != nil {
		t.Fatalf("读 Python 真相源 %v: %v", elems, err)
	}
	return b
}
