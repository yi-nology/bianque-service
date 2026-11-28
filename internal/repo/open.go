// Package repo GORM 数据访问（双方言共用：SQLite standalone / PostgreSQL cluster，Phase① §6.0）。
package repo

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/glebarez/sqlite"
	"github.com/oekit/gormx"
	"github.com/oekit/pkg/timex"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// Open 按 conf.Storage.Mode 开库。
// SQLite 开库 pragma：WAL（读写不互斥）+ busy_timeout=5000 + foreign_keys=ON；
// PostgreSQL 走 gorm.io/driver/postgres（pgx），经 ekit gormx.Open（方言中立）装配。
//
// **连接池必须显式传**（2026-10-20，生产就绪阻塞项 Top10 #2）：gormx 的
// WithConnectionPool 是 opt-in 的——不传它，gormx 内部的 `if cfg.configurePool`
// 不成立，于是 **database/sql 的缺省生效：MaxOpenConns=0（不限）**。PG 的
// max_connections 默认 100，故障链并发下会被打满 → 全站 "too many clients"
// （最可能的上线首日事故）。缺省值见 conf.applyDefaults（max_open=10 /
// max_idle=5 / lifetime=30m），分摊公式：副本数 × max_open ≤ PG
// max_connections 的 80%。
//
// ✅ gormx v0.9.0（gormx#76）起 `WithConnectionPool` 的参数顺序已对齐
// database/sql 习惯——**(maxOpenConns, maxIdleConns, connMaxLifetime)，open 在前**。
// 升级不改调用点=静默把上限设成 idle 值（同类型不报错）。v0.9.0 之前是
// (idle, open, lifetime)——若回退版本必须连这行一起回退。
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
		return openWithPool(sqlite.Open(dsn), cfg)
	case "postgres":
		return openWithPool(postgres.Open(cfg.Storage.Postgres.DSN), cfg)
	default:
		return nil, fmt.Errorf("未知 storage.mode: %q（sqlite|postgres）", cfg.Storage.Mode)
	}
}

// openWithPool 装配连接池（参数顺序见 Open 的 ⚠️ 说明）。缺省兜底在此再补一层
// ——conf.applyDefaults 正常已填，但本函数可能被测试等路径以裸 Config 调用，
// 此时不补就又回到「不限」的老坑。
func openWithPool(dialector gorm.Dialector, cfg *conf.Config) (*gorm.DB, error) {
	maxOpen, maxIdle := conf.DefaultPoolMaxOpen, conf.DefaultPoolMaxIdle
	lifetime := conf.DefaultPoolConnMaxLifetime
	if cfg != nil {
		if v := cfg.Storage.Pool.MaxOpenConns; v != nil && *v > 0 {
			maxOpen = *v
		}
		if v := cfg.Storage.Pool.MaxIdleConns; v != nil && *v >= 0 {
			maxIdle = *v
		}
		if d := cfg.Storage.Pool.ConnMaxLifetime; d > 0 {
			lifetime = time.Duration(d)
		}
	}
	return gormx.Open(dialector, gormx.WithConnectionPool(maxOpen, maxIdle, lifetime))
}

// Migrate AutoMigrate 全部核心表（§6.0：不手写两份 DDL，双方言同一来源，杜绝漂移）。
// 双副本并发首启会撞 PG 建表唯一约束（pg_class_relname_nsp_index：双方同刻 CREATE 同名
// 表，后提交方报 relation already exists，2026-09-19 杀主实测登记）——PG 路径全程挂
// 会话级咨询锁（含 AutoMigrate 阶段：批次四百八十八把锁从「仅编号迁移」提升到
// 「AutoMigrate+编号迁移」全程，双副本首启由锁串行化，重试退避只作极端兜底）；
// AutoMigrate 幂等（表已存在时只做 schema 比对），锁内重试一次即落在对端已建好的
// 表上；重试仍失败按真实错误启动失败，不吞。sqlite 走 busy_timeout 语义。
func Migrate(ctx context.Context, db *gorm.DB) error {
	return retryMigrate(ctx, func() error {
		return withMigrateLock(ctx, db, migrateAll)
	})
}

func migrateAll(ctx context.Context, db *gorm.DB) error {
	if err := db.WithContext(ctx).AutoMigrate(
		&model.Session{},
		&model.CaseStep{},
		&model.Approval{},
		&model.Event{},
		&model.ExpertToggle{},
		&model.McpToggle{},
		&model.UserAssetToggle{},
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
		&model.SessionRead{},
		&model.SessionTarget{},
		&model.SessionCompact{},
		&model.RequestSnapshot{},
		&model.ChainResume{},
		&model.InstanceHeartbeat{},
		&model.Feedback{},
		&model.AdmissionLog{},
		&model.Mandate{},
		&model.Effect{},
		&model.SessionTodo{},
		&model.SessionGrant{},
		&model.User{},
		&model.InviteCode{},
		&model.QuotaUsage{},
		&model.AccessLog{},
		&model.AuditLog{},
		&model.SchemaMigration{},
		&model.MemoryAtom{},
		&model.MemorySubjectPage{},
		&model.MemoryEntity{},
		&model.MemoryAlias{},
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
		&model.OidcFlow{},
		&model.QuotaLedger{},
		&model.QuotaLease{},
		&model.FinalizeOutbox{},
		&model.Invocation{},
		&model.EffectAction{},
		&model.EffectResource{},
		&model.EngineSnapshot{},
		&model.EngineEvent{},
	); err != nil {
		return err
	}
	// 版本化迁移（批次二百六十九）：AutoMigrate 基线之后跑编号注册表。原
	// dropLegacyColumns（pending_input 退役列）收编为迁移 0001（探测式 DROP 幂等，
	// 存量库重跑无害）——见 migrate.go。runMigrations 不带自锁：锁已由 Migrate 外层持有
	//（CLI 直跑编号迁移走 RunMigrations 自锁入口）。
	return runMigrations(ctx, db)
}

// migrateRetryBackoff 重试前的退避（包级变量仅为测试可缩短）。
var migrateRetryBackoff = 800 * time.Millisecond

// retryMigrate 并发首启冲突的收敛：任何 migrate 错误都值得重试一次——AutoMigrate 幂等，
// 重试的代价只有一次退避；不解析方言错误码（双方言同构），重试仍失败返回真实错误。
//
// 退避走 oekit/pkg/timex.SleepContext（批次六百三十八收编）：可中断 sleep 的
// 口径单源——手写 timer+select 每次都要自己保证「取消即返回 ctx.Err()」，
// 且 time.After 在取消分支下会留下一个未 Stop 的定时器。
func retryMigrate(ctx context.Context, run func() error) error {
	if err := run(); err == nil {
		return nil
	}
	if err := timex.SleepContext(ctx, migrateRetryBackoff); err != nil {
		return err
	}
	return run()
}
