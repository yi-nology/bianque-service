package kbgroup

import (
	"os"
	"path/filepath"
	"testing"
)

func TestKeyFromTitleNormalize(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"对主机做一次安全审计", "对主机做一次安全审计"},
		{"OOM 排查", "oom排查"},
		{"  系统 性能\t瓶颈\n", "系统性能瓶颈"},
		{"MySQL CPU 100%", "mysqlcpu100%"},
		{"", ""},
	}
	for _, c := range cases {
		if got := KeyFromTitle(c.in); got != c.want {
			t.Errorf("KeyFromTitle(%q)=%q want %q", c.in, got, c.want)
		}
	}
}

func TestKeyFromDoc(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	full := write("a.md", "# 案例 0908-2apd：对主机做一次安全审计\n\n- 会话：sess-x\n")
	if got := KeyFromDoc(full); got != "对主机做一次安全审计" {
		t.Errorf("full-width colon: got %q", got)
	}
	same := write("b.md", "# 案例 1008-zzzz：对主机 做 一次安全审计\n\n正文\n")
	if KeyFromDoc(full) != KeyFromDoc(same) {
		t.Errorf("同输入不同空白应同组: %q vs %q", KeyFromDoc(full), KeyFromDoc(same))
	}
	ascii := write("c.md", "# 案例 0909-1abc: 磁盘满了怎么清理\n")
	if got := KeyFromDoc(ascii); got != "磁盘满了怎么清理" {
		t.Errorf("half-width colon: got %q", got)
	}
	noColon := write("d.md", "# 案例 0909-node\n")
	if got := KeyFromDoc(noColon); got != "案例0909-node" {
		t.Errorf("无冒号整行成组: got %q", got)
	}
	nonCase := write("e.md", "## load-triage\n负载排查手册\n")
	if got := KeyFromDoc(nonCase); got != "" {
		t.Errorf("非 # 行应返回空: got %q", got)
	}
	if got := KeyFromDoc(filepath.Join(dir, "missing.md")); got != "" {
		t.Errorf("不可读应返回空: got %q", got)
	}
	emptyTitle := write("f.md", "# 案例 0909-x：\n")
	if got := KeyFromDoc(emptyTitle); got != "" {
		t.Errorf("空输入段应返回空: got %q", got)
	}
}

// 批571 gopkg 收编后本门面新增的三个导出面（TeamSlugOf / InputFromDoc /
// InputFromTitleLine）当时没有用例 ⇒ 逐包覆盖率记 40%（5 条门面语句只覆盖 2 条）。
// 这三个面各有生产消费方（检索按团队过滤、治理台展示用户输入段），补齐。
func TestTeamSlugOf(t *testing.T) {
	cases := []struct{ in, want string }{
		{"teams/alpha/x.md", "alpha"},
		{"teams/alpha/", "alpha"},
		{"teams/alpha", ""},    // 无后续段 ⇒ 非团队档形态
		{"teams//x.md", ""},    // 空 slug
		{"cases/x.md", ""},     // 全局归档
		{"knowledge/x.md", ""}, // 知识根手册
	}
	for _, c := range cases {
		if got := TeamSlugOf(c.in); got != c.want {
			t.Errorf("TeamSlugOf(%q)=%q want %q", c.in, got, c.want)
		}
	}
}

func TestInputFromDocAndTitleLine(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// 输入段是**人读形态**（未归一化），与组键归一化形态不同——两者必须同源解析。
	full := write("g.md", "# 案例 0908-2apd：帮我 看看磁盘\n")
	if got := InputFromDoc(full); got != "帮我 看看磁盘" {
		t.Errorf("InputFromDoc(全角冒号)=%q want %q", got, "帮我 看看磁盘")
	}
	if got := InputFromTitleLine("# 案例 C1：帮我看看磁盘"); got != "帮我看看磁盘" {
		t.Errorf("InputFromTitleLine(全角冒号)=%q want %q", got, "帮我看看磁盘")
	}
	if got := InputFromTitleLine("# 案例 C1: 半角冒号"); got != "半角冒号" {
		t.Errorf("InputFromTitleLine(半角冒号)=%q want %q", got, "半角冒号")
	}
	if got := InputFromTitleLine("# 旧格式整行成组"); got != "旧格式整行成组" {
		t.Errorf("InputFromTitleLine(无冒号)=%q want %q", got, "旧格式整行成组")
	}
	if got := InputFromTitleLine("不是标题行"); got != "" {
		t.Errorf("InputFromTitleLine(非标题行)=%q want 空串", got)
	}
	nonCase := write("h.md", "普通文档\n")
	if got := InputFromDoc(nonCase); got != "" {
		t.Errorf("InputFromDoc(非案例)=%q want 空串", got)
	}
	if got := InputFromDoc(filepath.Join(dir, "missing.md")); got != "" {
		t.Errorf("InputFromDoc(不可读)=%q want 空串", got)
	}
}
