package packknowledge

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSyncAndRemove(t *testing.T) {
	root := t.TempDir()
	packDir := filepath.Join(root, "experts", "p")
	kbDir := filepath.Join(root, "knowledge")
	if err := os.MkdirAll(filepath.Join(packDir, "knowledge", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "knowledge", "a.md"), []byte("A"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "knowledge", "sub", "b.markdown"), []byte("B"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "knowledge", "manifest.yaml"), []byte("api_version: 1"), 0o644); err != nil {
		t.Fatal(err)
	}

	files, err := Sync(packDir, kbDir, "p")
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if len(files) != 2 {
		t.Fatalf("files=%v", files)
	}
	for _, rel := range files {
		if _, err := os.Stat(filepath.Join(kbDir, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("物化文件缺失 %s: %v", rel, err)
		}
	}

	// 升级替换：删掉 b，新增 c。
	if err := os.Remove(filepath.Join(packDir, "knowledge", "sub", "b.markdown")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "knowledge", "c.md"), []byte("C"), 0o644); err != nil {
		t.Fatal(err)
	}
	files, err = Sync(packDir, kbDir, "p")
	if err != nil {
		t.Fatalf("Sync upgrade: %v", err)
	}
	if len(files) != 2 {
		t.Fatalf("upgrade files=%v", files)
	}
	if _, err := os.Stat(filepath.Join(kbDir, "packs", "p", "sub", "b.markdown")); !os.IsNotExist(err) {
		t.Fatalf("旧文件应被替换: %v", err)
	}

	removed, err := Remove(kbDir, "p")
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if len(removed) != 2 {
		t.Fatalf("removed=%v", removed)
	}
	if _, err := os.Stat(filepath.Join(kbDir, "packs", "p")); !os.IsNotExist(err) {
		t.Fatalf("缓存目录应被删除: %v", err)
	}
}

func TestSyncWithoutKnowledgeRemovesStale(t *testing.T) {
	root := t.TempDir()
	packDir := filepath.Join(root, "experts", "p")
	kbDir := filepath.Join(root, "knowledge")
	if err := os.MkdirAll(filepath.Join(kbDir, "packs", "p"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(kbDir, "packs", "p", "old.md"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	files, err := Sync(packDir, kbDir, "p")
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if len(files) != 1 || files[0] != "packs/p/old.md" {
		t.Fatalf("files=%v", files)
	}
	if _, err := os.Stat(filepath.Join(kbDir, "packs", "p")); !os.IsNotExist(err) {
		t.Fatalf("旧缓存应被删除: %v", err)
	}
}
