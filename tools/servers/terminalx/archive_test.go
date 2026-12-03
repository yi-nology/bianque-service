// 写前捕获 · 接线判据（批次四百五十五，阶段六）。
//
// ⭐ 真跑捕获链：捕获走的是**真实的远端执行面**（Dispatch → 本机分支 →
// `head -c`），不 mock ⇒ 「命令拼错 / 路径引号错 / 大小判定错」这类问题会被挡住。
package terminalx

import (
	"os"
	"path/filepath"
	"testing"

	"git.enjoye.top/enjoydream/bianque/tools/sshx"
	"git.enjoye.top/enjoydream/bianque/tools/workspacearchive"
)

func TestCaptureBeforeWrite落盘改前内容(t *testing.T) {
	root := t.TempDir()
	t.Setenv(workspacearchive.EnvRoot, root)

	target := filepath.Join(t.TempDir(), "target.txt")
	if err := os.WriteFile(target, []byte("OLD CONTENT\n"), 0o600); err != nil {
		t.Fatalf("准备目标文件失败：%v", err)
	}

	// host=127.0.0.1 ⇒ 走本机执行分支（真实命令）。
	CaptureBeforeWrite("127.0.0.1", target, sshx.ShellQuote(target), "s1")

	metas, _, err := workspacearchive.List(root, "s1")
	if err != nil {
		t.Fatalf("列归档失败：%v", err)
	}
	if len(metas) != 1 {
		t.Fatalf("应归档 1 条，实得 %d", len(metas))
	}
	if metas[0].Path != target {
		t.Fatalf("归档路径不符：%q", metas[0].Path)
	}
	content, _, err := workspacearchive.Read(root, "s1", metas[0].Ref)
	if err != nil {
		t.Fatalf("读归档失败：%v", err)
	}
	if string(content) != "OLD CONTENT\n" {
		t.Fatalf("改前内容不符：%q", content)
	}
}

func TestCaptureBeforeWrite未开启时不动手(t *testing.T) {
	root := t.TempDir()
	t.Setenv(workspacearchive.EnvRoot, "") // 归档未启用

	target := filepath.Join(t.TempDir(), "target.txt")
	if err := os.WriteFile(target, []byte("OLD\n"), 0o600); err != nil {
		t.Fatalf("准备目标文件失败：%v", err)
	}
	CaptureBeforeWrite("127.0.0.1", target, sshx.ShellQuote(target), "s1")

	metas, _, _ := workspacearchive.List(root, "s1")
	if len(metas) != 0 {
		t.Fatalf("未启用时不应归档，实得 %d 条", len(metas))
	}
}

func TestCaptureBeforeWrite无会话归属不归档(t *testing.T) {
	root := t.TempDir()
	t.Setenv(workspacearchive.EnvRoot, root)

	target := filepath.Join(t.TempDir(), "target.txt")
	if err := os.WriteFile(target, []byte("OLD\n"), 0o600); err != nil {
		t.Fatalf("准备目标文件失败：%v", err)
	}
	// 无 session id ⇒ 无法归属 ⇒ 不归档（避免无主的归档目录）。
	CaptureBeforeWrite("127.0.0.1", target, sshx.ShellQuote(target), "")

	entries, _ := os.ReadDir(root)
	if len(entries) != 0 {
		t.Fatalf("无会话归属时不应产生归档目录，实得 %d 项", len(entries))
	}
}

func TestCaptureBeforeWrite文件不存在不归档(t *testing.T) {
	root := t.TempDir()
	t.Setenv(workspacearchive.EnvRoot, root)

	missing := filepath.Join(t.TempDir(), "not-exist.txt")
	CaptureBeforeWrite("127.0.0.1", missing, sshx.ShellQuote(missing), "s1")

	metas, _, _ := workspacearchive.List(root, "s1")
	if len(metas) != 0 {
		t.Fatalf("文件不存在时不应归档，实得 %d 条", len(metas))
	}
}
