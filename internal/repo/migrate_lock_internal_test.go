package repo

// 迁移咨询锁钉连接回归（批次四百八十八，多副本首启挂死修复的守门员）。
//
// 缺陷形态（旧实现）：withMigrateLock 用 db.Exec 拿锁/解锁——两次调用各从连接池
// 取连接，锁在连接 X 上拿、解锁可能落在连接 Y（pg_advisory_unlock 跨会话是
// 空操作不报错）⇒ 锁随 X 归还池而泄漏（会话级锁不随归还释放）⇒ 第二个副本的
// 阻塞式 pg_advisory_lock 等到持锁连接关闭（池 lifetime 30m 级）= 首启挂死。
//
// 判据（钉在锁真正读取的量上）：
//  1. 锁内：从**第二条独立连接**（独立连接池）pg_try_advisory_lock 必须拿不到
//     ——证明锁真被持有（判据非空转）；
//  2. 锁释放后：同一独立连接 try 必须**立即可得**——证明解锁落在了持锁那条
//     连接上（旧实现这里红：try 返回 false = 锁泄漏）。
// PG 路径需真库（BQ_PG_DSN，与 pg_smoke_test 同惯例）；sqlite 路径单测钉直通语义。

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openSilent(dialector gorm.Dialector) (*gorm.DB, error) {
	return gorm.Open(dialector, &gorm.Config{Logger: logger.Discard})
}

// tryMigrateLock 从一条独立连接（独立池 = 独立 TCP 连接，绝不与 db 的池共享）
// 尝试拿迁移锁；返回 true = 锁空闲可得。调用方负责用 pg_advisory_unlock 还原。
func tryMigrateLock(ctx context.Context, dsn string) (bool, error) {
	db2, err := openSilent(postgres.Open(dsn))
	if err != nil {
		return false, err
	}
	sqlDB, err := db2.DB()
	if err != nil {
		return false, err
	}
	defer sqlDB.Close()
	var got bool
	err = db2.WithContext(ctx).Raw(`SELECT pg_try_advisory_lock(?)`, migrateLockKey).Scan(&got).Error
	if err != nil {
		return false, err
	}
	if got { // 拿到了就当场还原，避免污染后续判据
		_ = db2.WithContext(ctx).Exec(`SELECT pg_advisory_unlock(?)`, migrateLockKey).Error
	}
	return got, nil
}

func TestWithMigrateLockPinnedConnPG(t *testing.T) {
	dsn := os.Getenv("BQ_PG_DSN")
	if dsn == "" {
		t.Skip("BQ_PG_DSN 未设置，跳过 PG 咨询锁回归")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := openSilent(postgres.Open(dsn))
	if err != nil {
		t.Fatalf("连 PG 失败: %v", err)
	}

	ran := false
	err = withMigrateLock(ctx, db, func(ctx context.Context, tx *gorm.DB) error {
		ran = true
		// 判据①：锁内第二条独立连接必须拿不到（锁真被持有）
		free, err := tryMigrateLock(ctx, dsn)
		if err != nil {
			return err
		}
		if free {
			t.Error("锁内第二条连接竟拿到锁——判据空转（锁未真正持有）")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("withMigrateLock 失败: %v", err)
	}
	if !ran {
		t.Fatal("fn 未执行")
	}

	// 判据②：释放后第二条独立连接必须立即可得（旧实现红在这里：解锁落空操作、锁泄漏）
	free, err := tryMigrateLock(ctx, dsn)
	if err != nil {
		t.Fatalf("判据②查询失败: %v", err)
	}
	if !free {
		t.Error("withMigrateLock 返回后锁仍被持有——解锁未落在持锁连接上（泄漏形态=第二副本首启挂死）")
	}
}

func TestWithMigrateLockSQLitePassthrough(t *testing.T) {
	db, err := openSilent(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatalf("开 sqlite 失败: %v", err)
	}
	ran := false
	if err := withMigrateLock(context.Background(), db, func(ctx context.Context, tx *gorm.DB) error {
		ran = true
		return nil
	}); err != nil {
		t.Fatalf("sqlite 直通失败: %v", err)
	}
	if !ran {
		t.Fatal("sqlite 路径 fn 未执行")
	}
}
