// 工作区面判据（批次四百五十五）。
//
// 判据面打在**真正被读取的量**上：
//
//	· ls -la 解析：字段切分（文件名含空格不被切半）、类型/大小/属主判读、
//	  点开头文件标记、汇总行跳过；
//	· 远端路径归一（空=根、相对路径按根解释、去掉冗余段）；
//	· 截断时**不吐半个 UTF-8 字符**（多字节被切半 ⇒ 半个乱码）。
package workspace

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/oekit/logx"

	"git.enjoye.top/enjoydream/bianque/tools/workspacearchive"
)

func TestParseLSLong基本解析(t *testing.T) {
	out := `total 20
drwxr-xr-x 3 root root 4096 Oct 28 09:00 logs
-rw-r--r-- 1 root root 1234 Oct 27 08:11 app.log
lrwxrwxrwx 1 root root   11 Oct 27 08:11 current -> logs
`
	got := parseLSLong(out, "/var/log")
	if len(got) != 3 {
		t.Fatalf("应解析出 3 条，实得 %d", len(got))
	}
	if got[0].Type != "dir" || got[0].Name != "logs" || got[0].Path != "/var/log/logs" {
		t.Fatalf("目录条目错：%+v", got[0])
	}
	if got[1].Type != "file" || got[1].Size != 1234 || got[1].Owner != "root" || got[1].Group != "root" {
		t.Fatalf("文件条目错：%+v", got[1])
	}
	if got[1].ModifiedAt != "Oct 27 08:11" {
		t.Fatalf("日期应含三段：%q", got[1].ModifiedAt)
	}
	if got[2].Type != "link" {
		t.Fatalf("链接类型错：%+v", got[2])
	}
}

func TestParseLSLong文件名含空格不被切半(t *testing.T) {
	out := "-rw-r--r-- 1 root root 10 Oct 27 08:11 my report file.txt\n"
	got := parseLSLong(out, "/tmp")
	if len(got) != 1 {
		t.Fatalf("应解析出 1 条，实得 %d", len(got))
	}
	if got[0].Name != "my report file.txt" {
		t.Fatalf("文件名被切半：%q", got[0].Name)
	}
}

func TestParseLSLong跳过汇总行与非法行(t *testing.T) {
	out := `total 20
not-a-listing-line
-rw-r--r-- 1 root root 1 Oct 27 08:11 ok.txt
`
	got := parseLSLong(out, "/tmp")
	if len(got) != 1 || got[0].Name != "ok.txt" {
		t.Fatalf("应只留 1 条合法项：%+v", got)
	}
}

func TestParseLSLong隐藏文件标记(t *testing.T) {
	out := "-rw-r--r-- 1 root root 1 Oct 27 08:11 .config\n-rw-r--r-- 1 root root 1 Oct 27 08:11 app.log\n"
	got := parseLSLong(out, "/root")
	if !got[0].Hidden {
		t.Fatal("点开头文件应标记 hidden")
	}
	if got[1].Hidden {
		t.Fatal("普通文件不应标记 hidden")
	}
}

func TestNormalizeRemotePath(t *testing.T) {
	cases := map[string]string{
		"":            "/",
		"/":           "/",
		"  ":          "/",
		"/var/log":    "/var/log",
		"var/log":     "/var/log",
		"/var/log/":   "/var/log",
		"/var/../log": "/log",
		"/var//log":   "/var/log",
	}
	for in, want := range cases {
		if got := normalizeRemotePath(in); got != want {
			t.Fatalf("normalizeRemotePath(%q) = %q，期望 %q", in, got, want)
		}
	}
}

func TestTrimIncompleteUTF8不吐半个字符(t *testing.T) {
	full := []byte("扁鹊诊断")
	// 切在第 1 个字符中间（3 字节字符的第 2 字节处）。
	cut := full[:2]
	got := trimIncompleteUTF8(cut)
	if !utf8.Valid(got) {
		t.Fatalf("截断后应仍是合法 UTF-8：%q", got)
	}
	if len(got) != 0 {
		t.Fatalf("半个字符应被退掉，实得 %q", got)
	}
	// 完整串不动。
	if len(trimIncompleteUTF8(full)) != len(full) {
		t.Fatal("完整串不应被裁")
	}
}

func TestGuessMime(t *testing.T) {
	if guessMime("/a/b.md") != "text/markdown" {
		t.Fatalf("md mime 错：%s", guessMime("/a/b.md"))
	}
	if !strings.HasPrefix(guessMime("/a/b.json"), "application/") {
		t.Fatalf("json mime 错：%s", guessMime("/a/b.json"))
	}
}

func TestLooksBinary(t *testing.T) {
	if !looksBinary("abc\x00def") {
		t.Fatal("含 NUL 应判二进制")
	}
	if looksBinary("纯文本") {
		t.Fatal("纯文本不应判二进制")
	}
}

func TestListChanges与ReadChange读侧(t *testing.T) {
	root := t.TempDir()
	m := New(nil, nil, logx.NewStdLogger("workspace-test"), root)

	// 未开启（root 空）⇒ 返回空且 enabled=false（控制台据此显示「未开启」，
	// 而不是「没有改动」——两者含义完全不同）。
	m2 := New(nil, nil, logx.NewStdLogger("workspace-test"), "")
	changes, on, err := m2.ListChanges("s1")
	if err != nil || on || len(changes) != 0 {
		t.Fatalf("未开启应返回空+enabled=false：changes=%d on=%v err=%v", len(changes), on, err)
	}

	// 开启：先落一条归档，再由读侧列出并读回。
	ref := workspacearchive.Write(root, "s1", "10.0.0.1", "/var/log/app.log", []byte("OLD\n"), false)
	if ref == "" {
		t.Fatal("落归档失败")
	}
	changes, on, err = m.ListChanges("s1")
	if err != nil || !on || len(changes) != 1 {
		t.Fatalf("应列 1 条：changes=%d on=%v err=%v", len(changes), on, err)
	}
	if changes[0].Path != "/var/log/app.log" || changes[0].Host != "10.0.0.1" {
		t.Fatalf("条目内容不符：%+v", changes[0])
	}
	content, ch, err := m.ReadChange("s1", ref)
	if err != nil {
		t.Fatalf("读改前内容失败：%v", err)
	}
	if content != "OLD\n" {
		t.Fatalf("改前内容不符：%q", content)
	}
	if ch.Path != "/var/log/app.log" {
		t.Fatalf("读回的元信息不符：%+v", ch)
	}
}

func TestReadChange拒绝非法引用(t *testing.T) {
	root := t.TempDir()
	m := New(nil, nil, logx.NewStdLogger("workspace-test"), root)
	if _, _, err := m.ReadChange("s1", "../../etc/passwd"); err == nil {
		t.Fatal("非法引用应被拒（目录穿越面）")
	}
}
