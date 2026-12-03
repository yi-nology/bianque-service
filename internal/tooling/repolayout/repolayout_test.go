package repolayout

// 布局定位单源（批 680）：旧布局（仓根 main.go/background.go）与新布局
// （cmd/bianque/）都必须解析到；缺失时错误要列出尝试过的候选，便于定位。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, root, rel string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMainGoBothLayouts(t *testing.T) {
	legacy := t.TempDir()
	write(t, legacy, "main.go")
	if got, err := MainGo(legacy); err != nil || got != filepath.Join(legacy, "main.go") {
		t.Fatalf("旧布局应取仓根 main.go: %q %v", got, err)
	}

	cmdLayout := t.TempDir()
	write(t, cmdLayout, "cmd/bianque/main.go")
	if got, err := MainGo(cmdLayout); err != nil || got != filepath.Join(cmdLayout, "cmd", "bianque", "main.go") {
		t.Fatalf("新布局应取 cmd/bianque/main.go: %q %v", got, err)
	}

	empty := t.TempDir()
	if _, err := MainGo(empty); err == nil || !strings.Contains(err.Error(), "cmd/bianque/main.go") {
		t.Fatalf("缺失时错误应列出候选路径: %v", err)
	}
}

func TestBackgroundGoBothLayouts(t *testing.T) {
	legacy := t.TempDir()
	write(t, legacy, "background.go")
	if got, err := BackgroundGo(legacy); err != nil || got != filepath.Join(legacy, "background.go") {
		t.Fatalf("旧布局应取仓根 background.go: %q %v", got, err)
	}
	cmdLayout := t.TempDir()
	write(t, cmdLayout, "cmd/bianque/background.go")
	if got, err := BackgroundGo(cmdLayout); err != nil || got != filepath.Join(cmdLayout, "cmd", "bianque", "background.go") {
		t.Fatalf("新布局应取 cmd/bianque/background.go: %q %v", got, err)
	}
}

// 目录不算命中（防把目录当文件解析）。
func TestChooseIgnoresDirectory(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "main.go"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := MainGo(root); err == nil {
		t.Fatal("目录不应被当作入口文件")
	}
}
