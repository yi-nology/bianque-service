package configref

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// repoRoot 从本包目录（internal/tooling/configref）上溯到仓根。
func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("取工作目录失败: %v", err)
	}
	// <root>/internal/tooling/configref → 上溯三级到 <root>
	return filepath.Clean(filepath.Join(wd, "..", "..", ".."))
}

// TestConfigReferenceNoDrift 钉住「配置参考文档与结构体同源」。
//
// 为什么放测试而不是只放 Makefile 目标：Makefile 目标**可以被人跳过**
// （提交前忘了跑就漂了），而测试进 `make test`/`make race`——**跑不掉**。
// 漂移的参考文档比没有更坏（照着它配，配出来的键可能已不存在）。
func TestConfigReferenceNoDrift(t *testing.T) {
	root := repoRoot(t)
	confDir := filepath.Join(root, "internal", "conf")
	out := filepath.Join(root, "docs", "CONFIG_REFERENCE.md")

	want, err := Render(confDir)
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("读 %s 失败: %v（先跑 make config-ref 生成）", out, err)
	}
	if string(got) != want {
		t.Fatalf("配置参考文档与结构体漂移（%s）\n  重新生成：make config-ref\n  前 5 行差异：\n%s",
			out, firstDiffLines(string(got), want, 5))
	}
}

// TestRenderCoversAllTopLevelSections 抽查：生成结果必须覆盖若干关键段，
// 且键数与声明面量级相符（防「生成器静默产出空文档」——生成器自身的判据面坏了，
// 门禁会一路绿）。
func TestRenderCoversAllTopLevelSections(t *testing.T) {
	root := repoRoot(t)
	doc, err := Render(filepath.Join(root, "internal", "conf"))
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	for _, sec := range []string{"## server", "## storage", "## scheduler", "## llm", "## mcp"} {
		if !strings.Contains(doc, sec) {
			t.Errorf("生成文档缺少段 %q", sec)
		}
	}
	// 键数下限：配置面有 200+ 键，生成出几十行说明生成器漏了大部分字段。
	rows := strings.Count(doc, "\n| `")
	if rows < 150 {
		t.Errorf("生成文档只有 %d 行键，量级与配置面不符（生成器可能漏展开）", rows)
	}
}

// firstDiffLines 取前 n 行差异摘要。
func firstDiffLines(got, want string, n int) string {
	g := strings.Split(got, "\n")
	w := strings.Split(want, "\n")
	var b strings.Builder
	for i := 0; i < len(g) || i < len(w); i++ {
		var gg, ww string
		if i < len(g) {
			gg = g[i]
		}
		if i < len(w) {
			ww = w[i]
		}
		if gg != ww {
			b.WriteString("  - " + gg + "\n  + " + ww + "\n")
			n--
			if n <= 0 {
				break
			}
		}
	}
	return b.String()
}
