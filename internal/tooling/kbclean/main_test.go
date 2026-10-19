package kbclean

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// writeSessionDB 造一个含 bq_session 表的库，行为「正常 e2e 库」。
func writeSessionDB(t *testing.T, path string, rows [][2]string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("建目录: %v", err)
	}
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("开库 %s: %v", path, err)
	}
	defer closeDB(db)
	if err := db.Exec("CREATE TABLE bq_session (session_id TEXT, case_id TEXT)").Error; err != nil {
		t.Fatalf("建表 %s: %v", path, err)
	}
	for _, r := range rows {
		if err := db.Exec("INSERT INTO bq_session (session_id, case_id) VALUES (?, ?)", r[0], r[1]).Error; err != nil {
			t.Fatalf("插行 %s: %v", path, err)
		}
	}
}

// writeBareDB 造一个「跑批中断留下的半初始化库」——文件存在但没有 bq_session 表。
func writeBareDB(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("建目录: %v", err)
	}
	if err := os.WriteFile(path, []byte{}, 0o644); err != nil {
		t.Fatalf("写空库 %s: %v", path, err)
	}
}

// TestCollectE2ECaseIDsSkipsBadDB 钉住「单个坏库不得让整轮清点失败」。
//
// 2026-10-20 实弹：e2e 跑批中断留下 5 个缺 bq_session 表的库，
// collectE2ECaseIDs 对单库 Raw 失败直接 return err → 整轮 exit 1，
// 且报错完全不提真正原因（只说「读 xxx: SQL logic error: no such table」）。
// 修法：单库失败打印跳过、继续扫完其余库。
func TestCollectE2ECaseIDsSkipsBadDB(t *testing.T) {
	dir := t.TempDir()

	writeSessionDB(t, filepath.Join(dir, "data-e2e-9001", "bianque.db"), [][2]string{
		{"sess-9001-aaa", "1001-aaa"},
		{"sess-9001-bbb", ""},
	})
	// 两个坏库：无 bq_session 表
	writeBareDB(t, filepath.Join(dir, "data-e2e-9002", "bianque.db"))
	writeBareDB(t, filepath.Join(dir, "data-e2e-9003", "bianque.db"))

	ids, err := collectE2ECaseIDs(filepath.Join(dir, "data-e2e-*", "bianque.db"))
	if err != nil {
		t.Fatalf("坏库不应让整轮失败: %v", err)
	}
	for _, want := range []string{"sess-9001-aaa", "1001-aaa", "sess-9001-bbb"} {
		if !ids[want] {
			t.Errorf("应采集到 %q，实际集合=%v", want, ids)
		}
	}
	// 空 case_id 不应进集合（case_id 口径只收非空）
	if ids[""] {
		t.Error("空 case_id 不应进集合")
	}
}

// TestCollectE2ECaseIDsAllBad 钉住「全是坏库时也不报错」——返回空集合而非失败。
func TestCollectE2ECaseIDsAllBad(t *testing.T) {
	dir := t.TempDir()
	writeBareDB(t, filepath.Join(dir, "data-e2e-9004", "bianque.db"))
	writeBareDB(t, filepath.Join(dir, "data-e2e-9005", "bianque.db"))

	ids, err := collectE2ECaseIDs(filepath.Join(dir, "data-e2e-*", "bianque.db"))
	if err != nil {
		t.Fatalf("全坏库也应返回空集合而非错误: %v", err)
	}
	if len(ids) != 0 {
		t.Errorf("应为空集合，实际=%v", ids)
	}
}
