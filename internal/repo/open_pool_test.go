package repo

import (
	"path/filepath"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// TestOpenSetsConnectionPool 开库必须**设上连接池上限**。
//
// 为什么这是测试点（2026-10-20）：gormx 的 WithConnectionPool 是 opt-in 的——
// 不传它，gormx 内部的 `if cfg.configurePool` 不成立，于是 database/sql 的缺省
// 生效：**MaxOpenConns=0（不限）**。PG 的 max_connections 默认 100，故障链并发
// 下会被打满 → 全站 "too many clients"（生产就绪阻塞项 Top10 #2，最可能的
// 上线首日事故）。
//
// 断言的是 **DB 实际生效值**（sql.DB.Stats），不是 conf 里写的值——装配路径上
// 任何一处漏传/传反参数，只有这个断言能现形。
func TestOpenSetsConnectionPool(t *testing.T) {
	t.Run("裸 Config（未经 applyDefaults）也不回落成不限", func(t *testing.T) {
		// repo.Open 可能被测试等路径以裸 Config 调用——不补缺省就又回到
		// 「不限」的老坑。openWithPool 里的兜底就是为这条。
		cfg := &conf.Config{}
		cfg.Storage.Mode = "sqlite"
		cfg.Storage.SQLite.Path = filepath.Join(t.TempDir(), "t.db")

		db, err := Open(cfg)
		if err != nil {
			t.Fatalf("开库失败: %v", err)
		}
		sqlDB, _ := db.DB()
		got := sqlDB.Stats().MaxOpenConnections
		if got == 0 {
			t.Fatal("MaxOpenConnections=0（不限）——旧坑：会打满 PG max_connections")
		}
		if got != conf.DefaultPoolMaxOpen {
			t.Fatalf("MaxOpenConnections = %d, want %d（conf 缺省常量）", got, conf.DefaultPoolMaxOpen)
		}
	})
	t.Run("显式配置生效", func(t *testing.T) {
		cfg := &conf.Config{}
		cfg.Storage.Mode = "sqlite"
		cfg.Storage.SQLite.Path = filepath.Join(t.TempDir(), "t.db")
		v := 7
		cfg.Storage.Pool.MaxOpenConns = &v
		idle := 3
		cfg.Storage.Pool.MaxIdleConns = &idle

		db, err := Open(cfg)
		if err != nil {
			t.Fatalf("开库失败: %v", err)
		}
		sqlDB, _ := db.DB()
		if got := sqlDB.Stats().MaxOpenConnections; got != 7 {
			t.Fatalf("MaxOpenConnections = %d, want 7", got)
		}
	})
}
