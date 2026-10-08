package bianque

// 知识文档管理面纯函数回归（批次二百三十四）：路径消毒/穿越拒绝/清单来源与组键/
// 切块预览。handler 壳薄，核心判据全在这四个纯函数——覆盖它们即覆盖写面安全性。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSafeKnowledgeDocPath(t *testing.T) {
	root := t.TempDir()

	// 合法：cases/ 下 markdown
	full, err := safeKnowledgeDocPath(root, "cases/0908-abcd.md")
	if err != nil {
		t.Fatalf("合法路径被拒: %v", err)
	}
	if !strings.HasPrefix(full, filepath.Clean(root)) {
		t.Fatalf("越出根: %s", full)
	}

	// 穿越拒绝
	for _, bad := range []string{"../escape.md", "cases/../../x.md", "..\\x.md", ""} {
		if _, err := safeKnowledgeDocPath(root, bad); err == nil {
			t.Fatalf("穿越路径未被拒: %q", bad)
		}
	}

	// 非 markdown 拒绝
	if _, err := safeKnowledgeDocPath(root, "cases/x.txt"); err == nil {
		t.Fatal("非 .md 未被拒")
	}

	// 未配置目录拒绝
	if _, err := safeKnowledgeDocPath("", "x.md"); err == nil {
		t.Fatal("空 root 未被拒")
	}
}

func TestSanitizeKnowledgeDocName(t *testing.T) {
	cases := []struct{ in, want string }{
		{"手册.md", "手册.md"},
		{"运维手册", "运维手册.md"},
		{"notes.markdown", "notes.markdown"},
		{"/etc/passwd", "passwd.md"}, // base 提取+补后缀（落 knowledge 根，非原路径）
		{"a/b.md", "b.md"},           // 仅取 base
		{"..", ""},
		{"", ""},
		{"   ", ""},
	}
	for _, c := range cases {
		if got := sanitizeKnowledgeDocName(c.in); got != c.want {
			t.Fatalf("sanitize(%q)=%q want %q", c.in, got, c.want)
		}
	}
}

func TestListKnowledgeDocs(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "cases"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(rel, content string) {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(rel)), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("cases/0908-a.md", "# 案例 0908-a：检查本机内存\n\n正文\n")
	write("cases/0908-b.md", "# 案例 0908-b：检查本机内存\n\n正文\n") // 同组
	write("oom-triage.md", "# OOM 排查手册\n\n## 现象\n\n正文\n")
	write("notes.txt", "非 markdown 不入清单\n")

	docs := listKnowledgeDocs(dir)
	if len(docs) != 3 {
		t.Fatalf("docs=%d want 3", len(docs))
	}
	// updated_at 降序、组键语义（kbgroup：任何 # 标题行文件都产键——手册整行成组，
	// 案例「# 案例 id：输入」取冒号后段；同输入案例必同组）
	sameInput := map[string]bool{}
	for _, d := range docs {
		if d.Source == "cases" && d.Group != "" {
			sameInput[d.Group] = true
		}
	}
	if len(sameInput) != 1 {
		t.Fatalf("同输入两案例应共享一组，实得 %d 组: %v", len(sameInput), sameInput)
	}
	// 标题提取
	for _, d := range docs {
		if strings.HasSuffix(d.Path, "oom-triage.md") && !strings.Contains(d.Title, "OOM 排查手册") {
			t.Fatalf("标题提取失真: %q", d.Title)
		}
	}

	// 目录缺失=空
	if got := listKnowledgeDocs(filepath.Join(dir, "nope")); len(got) != 0 {
		t.Fatalf("缺失目录应返回空")
	}
}

func TestKnowledgeDocContentViewChunks(t *testing.T) {
	dir := t.TempDir()
	full := filepath.Join(dir, "manual.md")
	content := "# 手册\n\n总述。\n\n## 内存\n\n" + strings.Repeat("排查步骤。", 150) + "\n"
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	view, err := knowledgeDocContentView(dir, "manual.md", full)
	if err != nil {
		t.Fatal(err)
	}
	if view.ChunkCount < 2 {
		t.Fatalf("chunk_count=%d want >=2（标题+长正文切开）", view.ChunkCount)
	}
	found := false
	for _, c := range view.Chunks {
		if strings.HasPrefix(c, "【内存】") {
			found = true
		}
	}
	if !found {
		t.Fatalf("切块预览缺【内存】标题标注: %v", view.Chunks)
	}
	if view.Path != "manual.md" || view.Name != "manual.md" {
		t.Fatalf("path/name 失真: %s/%s", view.Path, view.Name)
	}
}
