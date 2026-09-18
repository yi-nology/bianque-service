// Package repo GORM 数据访问（双方言共用：SQLite standalone / PostgreSQL cluster，PHASE1_PLAN §6.0）。
package repo

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/ekit/data/gormx"
	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// Open 按 conf.Storage.Mode 开库。
// SQLite 开库 pragma：WAL（读写不互斥）+ busy_timeout=5000 + foreign_keys=ON；
// PostgreSQL 走 gorm.io/driver/postgres（pgx），经 ekit gormx.Open（方言中立）装配。
func Open(cfg *conf.Config) (*gorm.DB, error) {
	switch cfg.Storage.Mode {
	case "sqlite":
		path := cfg.Storage.SQLite.Path
		if dir := filepath.Dir(path); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("创建数据目录 %s 失败: %w", dir, err)
			}
		}
		dsn := fmt.Sprintf("%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)", path)
		return gormx.Open(sqlite.Open(dsn))
	case "postgres":
		return gormx.Open(postgres.Open(cfg.Storage.Postgres.DSN))
	default:
		return nil, fmt.Errorf("未知 storage.mode: %q（sqlite|postgres）", cfg.Storage.Mode)
	}
}

// Migrate AutoMigrate 全部核心表（§6.0：不手写两份 DDL，双方言同一来源，杜绝漂移）。
func Migrate(ctx context.Context, db *gorm.DB) error {
	return db.WithContext(ctx).AutoMigrate(
		&model.Session{},
		&model.CaseStep{},
		&model.Approval{},
		&model.Event{},
		&model.ExpertToggle{},
		&model.McpToggle{},
		&model.Credential{},
		&model.Automation{},
		&model.AutomationRun{},
		&model.Alert{},
		&model.ChainTemplate{},
	)
}
