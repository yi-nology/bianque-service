// Package repo GORM 数据访问（双方言共用：SQLite standalone / PostgreSQL cluster，PHASE1_PLAN §6.0）。
package repo

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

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
// 双副本并发首启会撞 PG 建表唯一约束（pg_class_relname_nsp_index：双方同刻 CREATE 同名
// 表，后提交方报 relation already exists，2026-09-19 杀主实测登记）——AutoMigrate 幂等
// （表已存在时只做 schema 比对），短退避后重试一次即落在对端已建好的表上；重试仍失败
// 按真实错误启动失败，不吞。
func Migrate(ctx context.Context, db *gorm.DB) error {
	return retryMigrate(ctx, func() error { return migrateAll(ctx, db) })
}

func migrateAll(ctx context.Context, db *gorm.DB) error {
	if err := db.WithContext(ctx).AutoMigrate(
		&model.Session{},
		&model.CaseStep{},
		&model.Approval{},
		&model.Event{},
		&model.ExpertToggle{},
		&model.McpToggle{},
		&model.Plugin{},
		&model.Credential{},
		&model.Automation{},
		&model.AutomationRun{},
		&model.Alert{},
		&model.AlertRoute{},
		&model.ChainTemplate{},
		&model.Setting{},
		&model.SessionShare{},
		&model.SessionInput{},
		&model.SessionTarget{},
		&model.SessionCompact{},
		&model.ChainResume{},
		&model.InstanceHeartbeat{},
		&model.Feedback{},
		&model.SessionTodo{},
		&model.SessionGrant{},
		&model.User{},
		&model.InviteCode{},
		&model.QuotaUsage{},
		&model.AccessLog{},
		&model.AuditLog{},
		&model.MemoryAtom{},
		&model.MemorySubjectPage{},
		&model.ImBinding{},
		&model.ImChannel{},
		&model.Attachment{},
		&model.Team{},
		&model.EvalSet{},
		&model.EvalRun{},
		&model.EvalCaseResult{},
		&model.TeamMember{},
		&model.WebhookSource{},
		&model.WebhookEvent{},
		&model.Artifact{},
		&model.ArtifactVersion{},
		&model.TicketSource{},
		&model.TicketLink{},
		&model.BrainBaseline{},
	); err != nil {
		return err
	}
	return dropLegacyColumns(ctx, db)
}

// dropLegacyColumns 启动期退役列清理（AutoMigrate 只增不删，退役列须显式 DROP）。
// pending_input：待编排输入已单源 bq_session_input（2026-10-03）——行内数据搬移由
// 原 MigratePendingInputLegacy 每启动执行、存量早已清空；2026-10-07 兼容清扫批撤除
// 该列本身（模型字段/迁移/兼容读一并退役）。
func dropLegacyColumns(ctx context.Context, db *gorm.DB) error {
	var n int
	switch db.Dialector.Name() {
	case "sqlite":
		if err := db.WithContext(ctx).Raw(
			`SELECT count(*) FROM pragma_table_info('bq_session') WHERE name = 'pending_input'`).Scan(&n).Error; err != nil {
			return err
		}
	case "postgres":
		if err := db.WithContext(ctx).Raw(
			`SELECT count(*) FROM information_schema.columns WHERE table_name = 'bq_session' AND column_name = 'pending_input'`).Scan(&n).Error; err != nil {
			return err
		}
	default:
		return nil // 未知方言不越位（AutoMigrate 已保证 schema 一致性）
	}
	if n == 0 {
		return nil
	}
	return db.WithContext(ctx).Exec(`ALTER TABLE bq_session DROP COLUMN pending_input`).Error
}

// migrateRetryBackoff 重试前的退避（包级变量仅为测试可缩短）。
var migrateRetryBackoff = 800 * time.Millisecond

// retryMigrate 并发首启冲突的收敛：任何 migrate 错误都值得重试一次——AutoMigrate 幂等，
// 重试的代价只有一次退避；不解析方言错误码（双方言同构），重试仍失败返回真实错误。
func retryMigrate(ctx context.Context, run func() error) error {
	if err := run(); err == nil {
		return nil
	}
	select {
	case <-time.After(migrateRetryBackoff):
	case <-ctx.Done():
		return ctx.Err()
	}
	return run()
}
