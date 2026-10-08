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
