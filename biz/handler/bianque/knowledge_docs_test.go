package bianque

// 知识文档管理面纯函数回归（批次二百三十四）：路径消毒/穿越拒绝/清单来源与组键/
// 切块预览。handler 壳薄，核心判据全在这四个纯函数——覆盖它们即覆盖写面安全性。

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/biz/model/knowledge"
	"git.enjoye.top/enjoydream/bianque/internal/agents"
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

// TestWriteKnowledgeDocFile 编辑写盘：全量替换、缺文件 ErrNotExist、目录拒。
func TestWriteKnowledgeDocFile(t *testing.T) {
	dir := t.TempDir()
	full := filepath.Join(dir, "cases", "edit.md")
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("# 旧正文\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeKnowledgeDocFile(full, "# 新正文\n\n更新后\n"); err != nil {
		t.Fatalf("edit: %v", err)
	}
	got, err := os.ReadFile(full)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "# 新正文\n\n更新后\n" {
		t.Fatalf("content = %q", got)
	}
	if err := writeKnowledgeDocFile(filepath.Join(dir, "missing.md"), "x"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing want ErrNotExist, got %v", err)
	}
	if err := writeKnowledgeDocFile(dir, "x"); !errors.Is(err, errKnowledgeDocIsDir) {
		t.Fatalf("dir want errKnowledgeDocIsDir, got %v", err)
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

// TestFilterKnowledgeDocs 服务端过滤（批次四百四十九）：生产 5998 篇时前端本地
// 过滤要先下载 1.4MB 全量 ⇒ 过滤必须落服务端。
func TestFilterKnowledgeDocs(t *testing.T) {
	mk := func(path, name, title, group, team string) *knowledge.KnowledgeDocView {
		v := knowledge.NewKnowledgeDocView()
		v.Path = path
		v.Name = name
		v.Title = title
		v.Group = group
		v.TeamSlug = team
		return v
	}
	docs := []*knowledge.KnowledgeDocView{
		mk("cases/oom.md", "oom.md", "案例 0908：OOM 排查", "oom排查", ""),
		mk("cases/ssh.md", "ssh.md", "案例 0909：SSH 审计", "ssh审计", ""),
		mk("teams/alpha/o.md", "o.md", "团队手册", "团队手册", "alpha"),
	}
	// 名称/标题/组键任一命中（大小写不敏感）。
	if got := filterKnowledgeDocs(docs, "oom", ""); len(got) != 1 || got[0].Path != "cases/oom.md" {
		t.Fatalf("按名称过滤应命中 1 条: %+v", got)
	}
	if got := filterKnowledgeDocs(docs, "SSH", ""); len(got) != 1 || got[0].Path != "cases/ssh.md" {
		t.Fatalf("按标题过滤（大小写不敏感）应命中 1 条: %+v", got)
	}
	if got := filterKnowledgeDocs(docs, "审计", ""); len(got) != 1 {
		t.Fatalf("按组键过滤应命中 1 条: %+v", got)
	}
	// 团队档过滤：只回该团队（global 档不含）。
	got := filterKnowledgeDocs(docs, "", "alpha")
	if len(got) != 1 || got[0].TeamSlug != "alpha" {
		t.Fatalf("团队过滤应只回该团队: %+v", got)
	}
	// 空过滤 ⇒ 原样返回（不复制、不丢）。
	if got := filterKnowledgeDocs(docs, "", ""); len(got) != 3 {
		t.Fatalf("空过滤应原样返回: %d", len(got))
	}
	// 无命中 ⇒ 空（不是 nil 之外的怪东西）。
	if got := filterKnowledgeDocs(docs, "zzz", ""); len(got) != 0 {
		t.Fatalf("无命中应为空: %+v", got)
	}
}

// TestPageKnowledgeDocs 服务端分页（批次四百四十九）：页码/页大小/越界。
func TestPageKnowledgeDocs(t *testing.T) {
	var docs []*knowledge.KnowledgeDocView
	for i := 0; i < 25; i++ {
		v := knowledge.NewKnowledgeDocView()
		v.Path = string(rune('a'+i)) + ".md"
		docs = append(docs, v)
	}
	// 第 1 页前 10 条。
	got := pageKnowledgeDocs(docs, 1, 10)
	if len(got) != 10 || got[0].Path != "a.md" {
		t.Fatalf("第 1 页应=前 10 条: %d %v", len(got), got[0].Path)
	}
	// 第 3 页 = 第 21~25 条（尾页不足整页）。
	got = pageKnowledgeDocs(docs, 3, 10)
	if len(got) != 5 || got[0].Path != "u.md" {
		t.Fatalf("第 3 页应=21~25 条: %d %v", len(got), got[0].Path)
	}
	// 越界页 ⇒ 空。
	if got := pageKnowledgeDocs(docs, 99, 10); len(got) != 0 {
		t.Fatalf("越界页应为空: %d", len(got))
	}
	// page_size 上限 200（防一次要 5998 条）。
	if got := pageKnowledgeDocs(docs, 1, 9999); len(got) != 25 {
		t.Fatalf("page_size 应被钳到 200（≥总数即全给）: %d", len(got))
	}
	// page<=0 ⇒ 全量（兼容旧调用）。
	if got := pageKnowledgeDocs(docs, 0, 10); len(got) != 25 {
		t.Fatalf("page=0 应全量: %d", len(got))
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

// TestKnowledgePackBlocked 控制台检索的包作用域过滤（批 680）：被本人关闭的包，
// 其语料不得出现在结果里；非包语料与未禁用的包不受影响。
func TestKnowledgePackBlocked(t *testing.T) {
	off := map[string]bool{"os-basics": true}
	cases := []struct {
		doc  string
		want bool
	}{
		{"packs/os-basics/k8s.md", true},
		{"packs/os-basics/sub/a.md", true},
		{"packs/other/a.md", false},
		{"cases/2026/a.md", false},
		{"teams/sre/a.md", false},
		{"manual.md", false},
	}
	for _, c := range cases {
		if got := knowledgePackBlocked(c.doc, off); got != c.want {
			t.Fatalf("knowledgePackBlocked(%q)=%v want %v", c.doc, got, c.want)
		}
	}
	// 空禁用集=零过滤（存量路径零开销）。
	if knowledgePackBlocked("packs/os-basics/k8s.md", nil) {
		t.Fatal("空禁用集不应过滤")
	}
}

// TestSkillVisibleForScope 技能读面与「我的插件」同口径（批 680）：本人关闭的技能
// 不出现在名册、正文不可读；未装配/无作用域时保持可见（读面降级不误杀）。
func TestSkillVisibleForScope(t *testing.T) {
	if !skillVisible(nil, "x") {
		t.Fatal("无作用域应可见")
	}
	sc := &agents.AssetScope{Skills: map[string]bool{"secret-skill": true}}
	if skillVisible(sc, "secret-skill") {
		t.Fatal("已关闭技能不应可见")
	}
	if !skillVisible(sc, "other-skill") {
		t.Fatal("未关闭技能应可见")
	}
}
