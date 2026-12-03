package promptsurface

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 端到端：-update 生成基线 → 无参数复查通过。两条路径都走真实 seed，
// 覆盖「写回 + 摘要 + 判据面全绿」的整体闭环。
func TestMainUpdateThenCheckPasses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "budget.tsv")
	if code := Main([]string{"-baseline", path, "-update"}); code != 0 {
		t.Fatalf("-update 应成功，实际 %d", code)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("基线未落盘: %v", err)
	}
	if !strings.HasPrefix(string(raw), "# 模型可见文本面预算基线") {
		t.Fatalf("基线缺文件头（纪律要写在人一定会看的文件里）: %q", string(raw[:40]))
	}
	if code := Main([]string{"-baseline", path}); code != 0 {
		t.Fatalf("刚生成的基线应通过，实际 %d", code)
	}
}

// 端到端：基线下调超过容差时 -update 必须拒写（一键降地板 = 关掉门禁）。
func TestMainUpdateRefusesBigDrop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "budget.tsv")
	if code := Main([]string{"-baseline", path, "-update"}); code != 0 {
		t.Fatalf("首次生成失败: %d", code)
	}
	raw, _ := os.ReadFile(path)
	// 把 @soul 的基线灌高 5000 字节：实测远低于它 ⇒ 属「超容差下降」。
	inflated := strings.Replace(string(raw), "@soul\t1045", "@soul\t6045", 1)
	if inflated == string(raw) {
		t.Fatalf("@soul 基线行形态变了，请更新本用例（避免用例静默失效）")
	}
	if err := os.WriteFile(path, []byte(inflated), 0o644); err != nil {
		t.Fatalf("写测试基线: %v", err)
	}
	if code := Main([]string{"-baseline", path, "-update"}); code != 1 {
		t.Fatalf("超容差下降应拒写并 exit 1，实际 %d", code)
	}
	after, _ := os.ReadFile(path)
	if string(after) != inflated {
		t.Fatal("拒写时基线必须原样不动")
	}
	if code := Main([]string{"-baseline", path, "-update", "-allow-drop"}); code != 0 {
		t.Fatalf("--allow-drop 应放行，实际 %d", code)
	}
}

// 门禁自身失败（2）：-dir 指到不存在的目录。
func TestMainBadDirExits2(t *testing.T) {
	if code := Main([]string{"-dir", filepath.Join(t.TempDir(), "absent"), "-dump"}); code != 2 {
		t.Fatalf("缺目录应 exit 2，实际 %d", code)
	}
}

// Change.String 三形态（日志可读性：新增/删除/变更要说清方向）。
func TestChangeString(t *testing.T) {
	cases := map[string]Change{
		"新增":     {Key: "a", To: 10},
		"删除":     {Key: "b", From: 10, Reason: "删除（单元已不存在）"},
		"updown": {Key: "c", From: 10, To: 20, Reason: "上抬"},
	}
	for want, c := range cases {
		if got := c.String(); !strings.Contains(got, want) && want != "updown" {
			t.Fatalf("%+v 的打印应含 %q，实际 %q", c, want, got)
		}
	}
	if got := cases["updown"].String(); !strings.Contains(got, "10 → 20") {
		t.Fatalf("变更应显示方向: %q", got)
	}
}

// Entry.Files 只列声明面文件（主文件 + includes），保留段为空。
func TestEntryFiles(t *testing.T) {
	e := Entry{PromptFile: "prompt.md", Includes: []string{"_shared/prompts/x.md"}}
	if got := strings.Join(e.Files(), ","); got != "prompt.md,_shared/prompts/x.md" {
		t.Fatalf("Files: %q", got)
	}
	if got := (Entry{Key: KeySoul}).Files(); len(got) != 0 {
		t.Fatalf("保留段不应有文件: %v", got)
	}
}
