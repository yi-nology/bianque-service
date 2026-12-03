// packknowledge 物化面的**边界分支**测试（补批626 新增文件后 pkgcov ratchet
// 记 69.2%，低于新包下限 70%——缺口全在下面这些边界分支上）。
//
// 物化面语义：包目录是内容唯一源，knowledge.dir/packs/<pack>/ 是派生缓存；
// 安装/升级 = 原子替换（先落 tmp 再 rename），卸载/禁用 = 删缓存并回报被删清单。
package packknowledge

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSyncRejectsEmptyArguments(t *testing.T) {
	// 注意参数序：packDir / knowledgeDir / pack —— 空的是 pack 与 knowledgeDir。
	if _, err := Sync(t.TempDir(), "/k", ""); err == nil {
		t.Error("pack 为空时应报错")
	}
	if _, err := Sync(t.TempDir(), "", "p"); err == nil {
		t.Error("knowledgeDir 为空时应报错")
	}
}

// packDir 下没有 knowledge（升级后包不再携带）⇒ 退化到 Remove：清旧缓存并回报清单。
func TestSyncWithoutKnowledgeFallsBackToRemove(t *testing.T) {
	knowledgeDir := t.TempDir()
	dst := filepath.Join(knowledgeDir, "packs", "p")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatalf("造目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dst, "old.md"), []byte("O"), 0o644); err != nil {
		t.Fatalf("造文件失败: %v", err)
	}
	files, err := Sync(t.TempDir(), knowledgeDir, "p")
	if err != nil {
		t.Fatalf("Sync 失败: %v", err)
	}
	if len(files) != 1 || files[0] != "packs/p/old.md" {
		t.Errorf("退化清缓存的被删清单 = %v，期望 [packs/p/old.md]", files)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Errorf("旧缓存未清（stat err = %v）", err)
	}
}

// 缓存本来就不存在 ⇒ 空操作（不报错、不回报清单）。
func TestRemoveMissingCacheIsNoop(t *testing.T) {
	files, err := Remove(t.TempDir(), "never-existed")
	if err != nil {
		t.Fatalf("Remove 失败: %v", err)
	}
	if len(files) != 0 {
		t.Errorf("无缓存时不应回报文档，实际 %v", files)
	}
}

func TestSyncRejectsNonDirectorySource(t *testing.T) {
	packDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(packDir, "knowledge"), []byte("not a dir"), 0o644); err != nil {
		t.Fatalf("造文件失败: %v", err)
	}
	if _, err := Sync(packDir, t.TempDir(), "p"); err == nil {
		t.Error("knowledge 不是目录时应报错")
	}
}

func TestSyncCopiesOnlyDocsAndSkipsSymlink(t *testing.T) {
	packDir := t.TempDir()
	kDir := filepath.Join(packDir, "knowledge")
	if err := os.MkdirAll(filepath.Join(kDir, "sub"), 0o755); err != nil {
		t.Fatalf("造目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(kDir, "a.md"), []byte("A"), 0o644); err != nil {
		t.Fatalf("造文件失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(kDir, "sub", "b.markdown"), []byte("B"), 0o644); err != nil {
		t.Fatalf("造文件失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(kDir, "skip.txt"), []byte("S"), 0o644); err != nil {
		t.Fatalf("造文件失败: %v", err)
	}
	// 符号链接不跟随（内容单源=普通文件）
	if err := os.Symlink(filepath.Join(kDir, "a.md"), filepath.Join(kDir, "link.md")); err != nil {
		t.Skipf("本机不支持符号链接: %v", err)
	}

	knowledgeDir := t.TempDir()
	docs, err := Sync(packDir, knowledgeDir, "pack1")
	if err != nil {
		t.Fatalf("Sync 失败: %v", err)
	}
	want := map[string]bool{"packs/pack1/a.md": true, "packs/pack1/sub/b.markdown": true}
	if len(docs) != len(want) {
		t.Fatalf("回报文档数 = %d（%v），期望 %d", len(docs), docs, len(want))
	}
	for _, d := range docs {
		if !want[d] {
			t.Errorf("意外文档 %q（非 .md/.markdown 或符号链接应被跳过）", d)
		}
	}
	if _, err := os.Stat(filepath.Join(knowledgeDir, "packs", "pack1", "a.md")); err != nil {
		t.Errorf("缓存未落盘: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(knowledgeDir, "packs", "pack1", "link.md")); !os.IsNotExist(err) {
		t.Errorf("符号链接不应被拷入缓存（lstat err = %v）", err)
	}
}

func TestRemoveReportsDeletedDocs(t *testing.T) {
	knowledgeDir := t.TempDir()
	dst := filepath.Join(knowledgeDir, "packs", "p")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatalf("造目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dst, "x.md"), []byte("X"), 0o644); err != nil {
		t.Fatalf("造文件失败: %v", err)
	}
	files, err := Remove(knowledgeDir, "p")
	if err != nil {
		t.Fatalf("Remove 失败: %v", err)
	}
	if len(files) != 1 || files[0] != "packs/p/x.md" {
		t.Errorf("被删清单 = %v，期望 [packs/p/x.md]", files)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Errorf("缓存目录未删除（stat err = %v）", err)
	}
	if files, err := Remove("", "p"); err != nil || files != nil {
		t.Errorf("Remove(空 knowledgeDir) = (%v, %v)，期望 (nil, nil)", files, err)
	}
	if files, err := Remove(knowledgeDir, ""); err != nil || files != nil {
		t.Errorf("Remove(空 pack) = (%v, %v)，期望 (nil, nil)", files, err)
	}
}
