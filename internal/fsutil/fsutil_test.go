// fsutil 包测试（补批598 下沉后缺失的逐包覆盖——本包原先零测试文件，
// pkgcov ratchet 按新包下限 70% 判红）。
//
// 钉住三件事：
//  1. 目录树递归拷贝：目录结构原样重建、文件内容逐字节一致；
//  2. skip 回调按**文件名**跳过（插件安装跳 .DS_Store/.git；markettool 同款）；
//  3. 源不存在时透传错误（不静默产出空目录树——调用方据此判失败）。
package fsutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCopyDirCopiesTreeAndSkipsByName(t *testing.T) {
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "out")
	if err := os.MkdirAll(filepath.Join(src, "sub", "deep"), 0o755); err != nil {
		t.Fatalf("造源目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatalf("造源文件失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "b.txt"), []byte("world"), 0o644); err != nil {
		t.Fatalf("造源文件失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(src, ".DS_Store"), []byte("junk"), 0o644); err != nil {
		t.Fatalf("造垃圾文件失败: %v", err)
	}

	var skipped []string
	err := CopyDir(src, dst, func(name string) bool {
		if name == ".DS_Store" {
			skipped = append(skipped, name)
			return true
		}
		return false
	})
	if err != nil {
		t.Fatalf("CopyDir 返回错误: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dst, "a.txt"))
	if err != nil {
		t.Fatalf("拷贝后读不到 a.txt: %v", err)
	}
	if string(got) != "hello" {
		t.Errorf("a.txt 内容 = %q，期望 %q", string(got), "hello")
	}

	got, err = os.ReadFile(filepath.Join(dst, "sub", "b.txt"))
	if err != nil {
		t.Fatalf("拷贝后读不到 sub/b.txt（目录结构未重建）: %v", err)
	}
	if string(got) != "world" {
		t.Errorf("sub/b.txt 内容 = %q，期望 %q", string(got), "world")
	}

	if _, err := os.Stat(filepath.Join(dst, ".DS_Store")); !os.IsNotExist(err) {
		t.Errorf("skip 的 .DS_Store 不应被拷贝（stat err = %v）", err)
	}
	if len(skipped) != 1 {
		t.Errorf("skip 回调触发次数 = %d，期望 1（只跳 .DS_Store 一次）", len(skipped))
	}
}

func TestCopyDirNilSkipCopiesEverything(t *testing.T) {
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "out")
	if err := os.WriteFile(filepath.Join(src, ".DS_Store"), []byte("junk"), 0o644); err != nil {
		t.Fatalf("造文件失败: %v", err)
	}
	if err := CopyDir(src, dst, nil); err != nil {
		t.Fatalf("CopyDir 返回错误: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dst, ".DS_Store")); err != nil {
		t.Errorf("skip=nil 时不应跳过任何文件（stat err = %v）", err)
	}
}

func TestCopyDirMissingSourceReturnsError(t *testing.T) {
	err := CopyDir(filepath.Join(t.TempDir(), "no-such-src"), filepath.Join(t.TempDir(), "out"), nil)
	if err == nil {
		t.Fatal("源目录不存在时应返回错误，不得静默成功")
	}
	if !strings.Contains(err.Error(), "no-such-src") && !os.IsNotExist(err) {
		t.Errorf("错误未指向缺失的源路径: %v", err)
	}
}
