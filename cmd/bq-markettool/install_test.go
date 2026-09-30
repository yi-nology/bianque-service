package main

import (
	"os"
	"path/filepath"
	"testing"
)

// install 子命令纯函数面：包定位/元读/落盘（网络与 git 路径走实弹）。

func writeMiniPack(t *testing.T, dir, name string) string {
	t.Helper()
	packDir := filepath.Join(dir, name)
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	packYAML := "api_version: 1\nname: " + name + "\nversion: 0.1.0\n"
	if err := os.WriteFile(filepath.Join(packDir, "pack.yaml"), []byte(packYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	return packDir
}

func TestFindPackDir(t *testing.T) {
	root := t.TempDir()
	// bianque-hub 布局：packs/<name>/pack.yaml。
	a := writeMiniPack(t, filepath.Join(root, "packs"), "alpha")
	b := writeMiniPack(t, filepath.Join(root, "packs"), "beta")

	if got, err := findPackDir(root, "alpha"); err != nil || got != a {
		t.Fatalf("显式包名应命中 packs/alpha，得到 %s (%v)", got, err)
	}
	if _, err := findPackDir(root, "ghost"); err == nil {
		t.Fatal("不存在的包应报错")
	}
	if _, err := findPackDir(root, ""); err == nil {
		t.Fatal("多包仓缺省应列名报错")
	}
	// 单包仓缺省自动选中。
	single := t.TempDir()
	c := writeMiniPack(t, single, "only-one")
	if got, err := findPackDir(single, ""); err != nil || got != c {
		t.Fatalf("单包仓缺省应命中，得到 %s (%v)", got, err)
	}
	_ = b
}

func TestReadPackMetaDefaults(t *testing.T) {
	dir := t.TempDir()
	packDir := writeMiniPack(t, dir, "demo")
	name, ver, err := readPackMeta(packDir)
	if err != nil || name != "demo" || ver != 1 {
		t.Fatalf("读元失败: %s/%d/%v", name, ver, err)
	}
	// name 缺省取目录名。
	p2 := filepath.Join(dir, "noname")
	if err := os.MkdirAll(p2, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p2, "pack.yaml"), []byte("api_version: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if name, _, err := readPackMeta(p2); err != nil || name != "noname" {
		t.Fatalf("name 缺省应取目录名: %s/%v", name, err)
	}
}

func TestDestInstall(t *testing.T) {
	src := t.TempDir()
	packDir := writeMiniPack(t, src, "demo")
	dest := t.TempDir()
	if err := destInstall(dest, packDir, "demo", "https://github.com/yi-nology/bianque-hub"); err != nil {
		t.Fatal(err)
	}
	// provenance.json 缺省补写（来源标记）。
	if _, err := os.Stat(filepath.Join(dest, "demo", "provenance.json")); err != nil {
		t.Fatal("落盘模式应补 provenance.json")
	}
	// 重复落盘拒绝。
	if err := destInstall(dest, packDir, "demo", ""); err == nil {
		t.Fatal("目标已存在应拒绝")
	}
}
