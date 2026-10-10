// migrate 版本化迁移框架（批次二百六十九，企业级 P0）：bq_schema_migrations 版本
// 账本 + 编号迁移注册表 + up/down CLI（`bianque migrate status|up|down`）。
//
// 与 AutoMigrate 的分工（纪律）：AutoMigrate 恒为基线 v0（双方言同一来源、只增不删、
// 模型即 schema 单源——§6.0 不手写两份 DDL 的铁律不破）；本框架只承载 AutoMigrate
// 表达不了的 DDL/数据修订（退役列 DROP、数据回填、索引重建）。二者在 Migrate() 内
// 顺序执行：先 AutoMigrate 补齐模型面，再跑编号迁移。
//
// 多副本安全：PG 用会话级咨询锁（pg_advisory_lock）串行化并发首启；sqlite 天然
// 单写者（WAL+busy_timeout 已配）。每笔迁移单事务：Up+账本行同落，半途失败整体
// 回滚不留「跑了没记账」的悬空态。
//
// checksum=sha256(version|name)：注册表已应用条目被改名/换序即启动 ERROR（漂移
// 显形优于静默错跑）；Down 为 nil=不可逆，down 时报错明示而非静默跳过。
package repo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// migrateLockKey PG 会话级咨询锁键（与审计链的 xact 锁键不同值，互不干扰）。
const migrateLockKey int64 = 20261011

// Migration 单笔版本化迁移。Up 必须幂等可重入（重试/并发窗口容错）；Down nil=
// 不可逆（回滚走备份还原，见 docs/UPGRADE_ROLLBACK_RUNBOOK.md 决策树）。
type Migration struct {
	Version int
	Name    string
	Up      func(ctx context.Context, db *gorm.DB) error
	Down    func(ctx context.Context, db *gorm.DB) error
}

// migrations 注册表（单源；Version 严格递增，init 自检钉死）。
// 0001 收编原 dropLegacyColumns（pending_input 退役列，2026-10-07 兼容清扫批）——
// 框架上线即有真实住户，且探测式 DROP 幂等，存量库（列已删）重跑无害。
var migrations = []Migration{
	{
		Version: 1,
		Name:    "drop_session_pending_input",
		Up:      dropPendingInputColumn,
		Down:    nil, // 列数据已废弃清空，不可逆（还原走备份）
	},
}

func init() {
	for i := 1; i < len(migrations); i++ {
		if migrations[i].Version <= migrations[i-1].Version {
			panic(fmt.Sprintf("migrations 注册表 Version 必须严格递增: %d <= %d",
				migrations[i].Version, migrations[i-1].Version))
		}
	}
}

// MigrationChecksum 账本防漂移校验和（version|name 的 sha256）。
func MigrationChecksum(version int, name string) string {
	sum := sha256.Sum256([]byte(strconv.Itoa(version) + "|" + name))
	return hex.EncodeToString(sum[:])
}

// Migrations 注册表只读视图（CLI status 用）。
func Migrations() []Migration { return migrations }

// RunMigrations 执行全部未应用迁移（Migrate() 尾调用；CLI up 同入口）。
// 已应用条目校验 checksum，漂移即错（不猜、不静默重跑）。
func RunMigrations(ctx context.Context, db *gorm.DB) error {
	return withMigrateLock(ctx, db, func(ctx context.Context, db *gorm.DB) error {
		applied, err := appliedMigrations(ctx, db)
		if err != nil {
			return err
		}
		for _, m := range migrations {
			row, ok := applied[m.Version]
			if ok {
				want := MigrationChecksum(m.Version, m.Name)
				if row.Checksum != want {
					return fmt.Errorf("迁移 %d  checksum 漂移（账本 %s != 注册表 %s，name=%q）：注册表被改或账本被篡改，禁止启动",
						m.Version, row.Checksum, want, m.Name)
				}
				continue
			}
			if err := applyOne(ctx, db, m); err != nil {
				return fmt.Errorf("迁移 %d(%s) 失败: %w", m.Version, m.Name, err)
			}
		}
		return nil
	})
}

// applyOne 单笔事务：Up+账本行同落。
func applyOne(ctx context.Context, db *gorm.DB, m Migration) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := m.Up(ctx, tx); err != nil {
			return err
		}
		return tx.Create(&model.SchemaMigration{
			Version: m.Version, Name: m.Name,
			Checksum:  MigrationChecksum(m.Version, m.Name),
			AppliedAt: time.Now(),
		}).Error
	})
}

// MigrateDown 回退最后一笔已应用迁移（Down nil=不可逆报错明示）。--to 语义由
// CLI 循环调用本函数实现（逐笔回退，每笔独立事务）。
func MigrateDown(ctx context.Context, db *gorm.DB) error {
	return withMigrateLock(ctx, db, func(ctx context.Context, db *gorm.DB) error {
		applied, err := appliedMigrations(ctx, db)
		if err != nil {
			return err
		}
		versions := make([]int, 0, len(applied))
		for v := range applied {
			versions = append(versions, v)
		}
		if len(versions) == 0 {
			return fmt.Errorf("账本为空，无可回退")
		}
		sort.Sort(sort.Reverse(sort.IntSlice(versions)))
		top := versions[0]
		var m *Migration
		for i := range migrations {
			if migrations[i].Version == top {
				m = &migrations[i]
				break
			}
		}
		if m == nil {
			return fmt.Errorf("账本版本 %d 不在注册表（注册表被裁剪？）——人工核对后删账本行", top)
		}
		if m.Down == nil {
			return fmt.Errorf("迁移 %d(%s) 不可逆（Down=nil）——回滚走备份还原，见 docs/UPGRADE_ROLLBACK_RUNBOOK.md", top, m.Name)
		}
		return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := m.Down(ctx, tx); err != nil {
				return err
			}
			return tx.Where("version = ?", top).Delete(&model.SchemaMigration{}).Error
		})
	})
}

// MigrationStatus CLI status 行。
type MigrationStatus struct {
	Version   int
	Name      string
	Applied   bool
	AppliedAt time.Time
	Irreversible bool
}

// MigrateStatus 账本×注册表对账视图（含账本有而注册表无的孤儿版本，Applied 标真
// Name 标 orphan）。
func MigrateStatus(ctx context.Context, db *gorm.DB) ([]MigrationStatus, error) {
	applied, err := appliedMigrations(ctx, db)
	if err != nil {
		return nil, err
	}
	out := make([]MigrationStatus, 0, len(migrations)+len(applied))
	seen := map[int]bool{}
	for _, m := range migrations {
		st := MigrationStatus{Version: m.Version, Name: m.Name, Irreversible: m.Down == nil}
		if row, ok := applied[m.Version]; ok {
			st.Applied = true
			st.AppliedAt = row.AppliedAt
		}
		seen[m.Version] = true
		out = append(out, st)
	}
	for v, row := range applied {
		if !seen[v] {
			out = append(out, MigrationStatus{Version: v, Name: row.Name + " (orphan)", Applied: true, AppliedAt: row.AppliedAt})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, nil
}

func appliedMigrations(ctx context.Context, db *gorm.DB) (map[int]model.SchemaMigration, error) {
	var rows []model.SchemaMigration
	if err := db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int]model.SchemaMigration, len(rows))
	for _, r := range rows {
		out[r.Version] = r
	}
	return out, nil
}

// withMigrateLock 多副本串行化：PG 会话级咨询锁（拿锁→跑→释放）；sqlite/未知方言
// 直接跑（单写者语义已由 WAL+busy_timeout 承担）。
func withMigrateLock(ctx context.Context, db *gorm.DB, fn func(context.Context, *gorm.DB) error) error {
	if db.Dialector.Name() != "postgres" {
		return fn(ctx, db)
	}
	if err := db.WithContext(ctx).Exec(`SELECT pg_advisory_lock(?)`, migrateLockKey).Error; err != nil {
		return fmt.Errorf("迁移咨询锁获取失败: %w", err)
	}
	defer func() {
		// 释放锁用独立 ctx（调用方 ctx 可能已取消，锁必须放——否则持锁连接归还池后
		// 后续迁移全阻塞）。
		rctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = db.WithContext(rctx).Exec(`SELECT pg_advisory_unlock(?)`, migrateLockKey).Error
	}()
	return fn(ctx, db)
}

// dropPendingInputColumn 迁移 0001（收编自原 dropLegacyColumns，语义不变）：
// pending_input 退役列探测式 DROP（AutoMigrate 只增不删；双方言探测分支）。
func dropPendingInputColumn(ctx context.Context, db *gorm.DB) error {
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
