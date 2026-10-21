package repo

// 内部测试包共享夹具：内存 SQLite + 完整 Migrate（AutoMigrate + 版本化迁移），
// 与生产 Open 路径同一 schema 来源——测试不手写 DDL，避免「测的表结构与跑的不是一个」。
//
// 为什么放 package repo 而不是 repo_test：本仓 archcheck 规则禁止外部测试包
// import 被测包（package repo_test 会 import 自身被测包 ⇒ 判红）。

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// repoFixture 开一个内存 SQLite 库并跑完整迁移，返回库与 ctx。
//
// 连接池压到 1：内存库是「每连接一份」，>1 个连接会读到另一份空库（表不存在）。
func repoFixture(t *testing.T) (*gorm.DB, context.Context) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	ctx := context.Background()
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	return db, ctx
}
