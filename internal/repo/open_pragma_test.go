package repo

import (
	"path/filepath"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// TestOpenSQLitePragmas SQLite 开库 pragma 必须是 WAL + synchronous=NORMAL。
//
// synchronous 缺省 FULL 会在每个事务提交时 fsync——2026-12-04 prod-home 实弹：
// rpi/USB 盘上单条 engine_event 写 0.5–0.9s，高 token 会话的事件流把写者打成
// 瓶颈，读请求排队等锁最长 ~10s（API 固定超时的真因）。WAL 下 NORMAL 只在
// checkpoint 时 fsync：掉电最多丢最近若干事务，库不损坏（SQLite 官方推荐）。
//
// 断言 DB **实际生效值**（PRAGMA 读回），不是 DSN 字符串——装配路径改动
// （换 DSN 拼接、加 pragma 覆盖）只有读回能抓到。
func TestOpenSQLitePragmas(t *testing.T) {
	cfg := &conf.Config{}
	cfg.Storage.Mode = "sqlite"
	cfg.Storage.SQLite.Path = filepath.Join(t.TempDir(), "t.db")

	db, err := Open(cfg)
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("取 sql.DB: %v", err)
	}
	defer sqlDB.Close()

	var journal string
	if err := db.Raw("PRAGMA journal_mode").Scan(&journal).Error; err != nil {
		t.Fatalf("读 journal_mode: %v", err)
	}
	if !strings.EqualFold(journal, "wal") {
		t.Fatalf("journal_mode = %q，期望 wal", journal)
	}

	var sync int
	if err := db.Raw("PRAGMA synchronous").Scan(&sync).Error; err != nil {
		t.Fatalf("读 synchronous: %v", err)
	}
	// SQLite 常量：0=OFF 1=NORMAL 2=FULL 3=EXTRA
	if sync != 1 {
		t.Fatalf("synchronous = %d，期望 1（NORMAL；缺省 FULL=2 在慢盘上每提交 fsync）", sync)
	}

	var fk int
	if err := db.Raw("PRAGMA foreign_keys").Scan(&fk).Error; err != nil {
		t.Fatalf("读 foreign_keys: %v", err)
	}
	if fk != 1 {
		t.Fatalf("foreign_keys = %d，期望 1", fk)
	}
}
