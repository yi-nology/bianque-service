// 改动归档格式契约判据（批次四百五十五，阶段六）。
//
// ⭐ 判据面是**落盘格式**：写侧（terminalx 工具进程）与读侧（扁鹊后端）共用本包
// ⇒ 格式的每次改动都被这里钉住；读侧列不出条目的那类「静默漂移」会被挡住。
package workspacearchive

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteListRead往返(t *testing.T) {
	root := t.TempDir()
	ref := Write(root, "s1", "10.0.0.1", "/var/log/app.log", []byte("old content\n"), false)
	if ref == "" {
		t.Fatal("应归档成功")
	}
	metas, dir, err := List(root, "s1")
	if err != nil {
		t.Fatalf("列归档失败：%v", err)
	}
	if len(metas) != 1 {
		t.Fatalf("应有 1 条，实得 %d", len(metas))
	}
	m := metas[0]
	if m.Ref != ref || m.Path != "/var/log/app.log" || m.Host != "10.0.0.1" || m.SessionID != "s1" {
		t.Fatalf("元信息不符：%+v", m)
	}
	if m.Truncated || m.Size != len("old content\n") {
		t.Fatalf("大小/截断位不符：%+v", m)
	}
	content, _, err := Read(root, "s1", ref)
	if err != nil {
		t.Fatalf("读归档失败：%v", err)
	}
	if string(content) != "old content\n" {
		t.Fatalf("内容不符：%q", content)
	}
	// 落盘布局：<root>/<session>/<ref>.old + <ref>.meta.json
	if _, err := os.Stat(filepath.Join(dir, ref+OldSuffix)); err != nil {
		t.Fatalf("缺 .old 文件：%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ref+MetaSuffix)); err != nil {
		t.Fatalf("缺 .meta.json 文件：%v", err)
	}
}

func TestWrite空内容不归档(t *testing.T) {
	root := t.TempDir()
	// 新建文件（无旧内容）⇒ 没有 diff 面 ⇒ 不归档。
	if ref := Write(root, "s1", "h", "/a", nil, false); ref != "" {
		t.Fatalf("空内容不应归档，实得 ref=%q", ref)
	}
	metas, _, _ := List(root, "s1")
	if len(metas) != 0 {
		t.Fatalf("不应有条目，实得 %d", len(metas))
	}
}

func TestWrite超限只留标记(t *testing.T) {
	root := t.TempDir()
	ref := Write(root, "s1", "h", "/big", nil, true)
	if ref == "" {
		t.Fatal("超限也应留标记条目")
	}
	metas, dir, _ := List(root, "s1")
	if len(metas) != 1 || !metas[0].Truncated {
		t.Fatalf("应有 1 条且标记截断：%+v", metas)
	}
	// 超限 ⇒ 不落全文。
	if _, err := os.Stat(filepath.Join(dir, ref+OldSuffix)); !os.IsNotExist(err) {
		t.Fatalf("超限不应落全文文件（err=%v）", err)
	}
}

func TestValidRef拒绝路径穿越(t *testing.T) {
	bad := []string{"", "../etc/passwd", "a/b", `a\b`, "..", "a..b", strings.Repeat("x", 129)}
	for _, r := range bad {
		if ValidRef(r) {
			t.Fatalf("非法引用 %q 应被拒", r)
		}
	}
	for _, ok := range []string{"123-456", "a_b.c", "abc"} {
		if !ValidRef(ok) {
			t.Fatalf("合法引用 %q 应通过", ok)
		}
	}
}

func Test会话目录不越出归档根(t *testing.T) {
	root := t.TempDir()
	// 会话 id 带路径分隔符 ⇒ 必须被净化（不能落到 root 之外）。
	dir := SessionDir(root, "../../etc")
	if !strings.HasPrefix(dir, root) {
		t.Fatalf("会话目录越出归档根：%s", dir)
	}
}

func TestList不存在会话返回空不报错(t *testing.T) {
	root := t.TempDir()
	metas, _, err := List(root, "nope")
	if err != nil {
		t.Fatalf("不存在的会话应返回空且不报错：%v", err)
	}
	if len(metas) != 0 {
		t.Fatalf("应为空，实得 %d", len(metas))
	}
}

func Test条数护栏删最旧(t *testing.T) {
	root := t.TempDir()
	// 写 KeepPerSession+3 条 ⇒ 最旧的 3 条应被删（保留 KeepPerSession 条）。
	for i := 0; i < KeepPerSession+3; i++ {
		if ref := Write(root, "s1", "h", "/f", []byte("x"), false); ref == "" {
			t.Fatalf("第 %d 条归档失败", i)
		}
	}
	metas, _, err := List(root, "s1")
	if err != nil {
		t.Fatalf("列归档失败：%v", err)
	}
	if len(metas) != KeepPerSession {
		t.Fatalf("护栏后应保留 %d 条，实得 %d", KeepPerSession, len(metas))
	}
}

func TestRead非法引用报错(t *testing.T) {
	root := t.TempDir()
	if _, _, err := Read(root, "s1", "../x"); err == nil {
		t.Fatal("非法引用应报错")
	}
}

func TestEnabled随env(t *testing.T) {
	t.Setenv(EnvRoot, "")
	if Enabled() {
		t.Fatal("env 为空时应为未启用")
	}
	t.Setenv(EnvRoot, "/tmp/x")
	if !Enabled() {
		t.Fatal("env 非空时应为启用")
	}
}
