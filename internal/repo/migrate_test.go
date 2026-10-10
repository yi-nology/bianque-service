// migrate 框架单测（批次二百六十九）：账本落账/幂等重跑/checksum 漂移显形/
// down 回退与不可逆明示/status 对账（含孤儿版本）。
package repo

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func openMigrateDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.SchemaMigration{}, &model.Session{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// withFakeMigration 临时追加一笔注册表条目（包级 var，测试后还原）。
func withFakeMigration(t *testing.T, m Migration) {
	t.Helper()
	orig := migrations
	migrations = append(append([]Migration{}, orig...), m)
	t.Cleanup(func() { migrations = orig })
}

func TestRunMigrationsLedgerAndIdempotent(t *testing.T) {
	db := openMigrateDB(t)
	ctx := context.Background()

	// 0001 幂等：bq_session 无 pending_input 列（AutoMigrate 模型早已退役该字段），
	// 探测 0 即 no-op；账本仍须落一行（「已应用」与「无事可做」同账）。
	if err := RunMigrations(ctx, db); err != nil {
		t.Fatal(err)
	}
	var rows []model.SchemaMigration
	if err := db.Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Version != 1 || rows[0].Name != "drop_session_pending_input" {
		t.Fatalf("账本应落 0001: %+v", rows)
	}
	if rows[0].Checksum != MigrationChecksum(1, "drop_session_pending_input") {
		t.Fatal("checksum 应为 sha256(version|name)")
	}
	// 重跑幂等：不重复落账。
	if err := RunMigrations(ctx, db); err != nil {
		t.Fatal(err)
	}
	var n int64
	db.Model(&model.SchemaMigration{}).Count(&n)
	if n != 1 {
		t.Fatalf("重跑不应重复落账: %d", n)
	}
}

func TestMigration0001DropsColumn(t *testing.T) {
	db := openMigrateDB(t)
	ctx := context.Background()
	// 造存量形态：手工加回退役列+塞数据行（模拟 2026-10-07 前的老库）。
	if err := db.Exec(`ALTER TABLE bq_session ADD COLUMN pending_input TEXT`).Error; err != nil {
		t.Fatal(err)
	}
	if err := dropPendingInputColumn(ctx, db); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.Raw(`SELECT count(*) FROM pragma_table_info('bq_session') WHERE name = 'pending_input'`).Scan(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatal("pending_input 列应被 DROP")
	}
	// 幂等：列已不在，重跑无害。
	if err := dropPendingInputColumn(ctx, db); err != nil {
		t.Fatalf("重跑应无害: %v", err)
	}
}

func TestMigrationChecksumDrift(t *testing.T) {
	db := openMigrateDB(t)
	ctx := context.Background()
	if err := RunMigrations(ctx, db); err != nil {
		t.Fatal(err)
	}
	// 篡改账本 checksum（注册表被改/账本被动的漂移显形面）。
	if err := db.Model(&model.SchemaMigration{}).Where("version = ?", 1).
		Update("checksum", "deadbeef").Error; err != nil {
		t.Fatal(err)
	}
	err := RunMigrations(ctx, db)
	if err == nil || !strings.Contains(err.Error(), "checksum 漂移") {
		t.Fatalf("漂移应拒绝启动: %v", err)
	}
}

func TestMigrateDownReversibleAndIrreversible(t *testing.T) {
	db := openMigrateDB(t)
	ctx := context.Background()

	// 不可逆条目（0001 本身 Down=nil）：down 明示报错。
	if err := RunMigrations(ctx, db); err != nil {
		t.Fatal(err)
	}
	err := MigrateDown(ctx, db)
	if err == nil || !strings.Contains(err.Error(), "不可逆") {
		t.Fatalf("不可逆应明示: %v", err)
	}

	// 可逆假条目：up 落账 → down 回退（Down 被调+账本行删除）。
	downCalled := false
	withFakeMigration(t, Migration{
		Version: 900, Name: "fake_reversible",
		Up:   func(ctx context.Context, db *gorm.DB) error { return nil },
		Down: func(ctx context.Context, db *gorm.DB) error { downCalled = true; return nil },
	})
	if err := RunMigrations(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := MigrateDown(ctx, db); err != nil {
		t.Fatalf("可逆条目 down 应成功: %v", err)
	}
	if !downCalled {
		t.Fatal("Down 应被调用")
	}
	var n int64
	db.Model(&model.SchemaMigration{}).Where("version = ?", 900).Count(&n)
	if n != 0 {
		t.Fatal("down 后账本行应删除")
	}
	// 再 down：顶上剩 0001 不可逆，明示。
	if err := MigrateDown(ctx, db); err == nil || !strings.Contains(err.Error(), "不可逆") {
		t.Fatalf("应停在不可逆条目: %v", err)
	}
}

func TestMigrateStatusReconciliation(t *testing.T) {
	db := openMigrateDB(t)
	ctx := context.Background()
	// 孤儿账本行（注册表被裁剪的显形面）。
	if err := db.Create(&model.SchemaMigration{Version: 777, Name: "gone",
		Checksum: MigrationChecksum(777, "gone")}).Error; err != nil {
		t.Fatal(err)
	}
	if err := RunMigrations(ctx, db); err != nil {
		t.Fatal(err)
	}
	rows, err := MigrateStatus(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("应含 0001+孤儿: %+v", rows)
	}
	if rows[0].Version != 1 || !rows[0].Applied || !rows[0].Irreversible {
		t.Fatalf("0001 状态不符: %+v", rows[0])
	}
	if rows[1].Version != 777 || !strings.Contains(rows[1].Name, "orphan") {
		t.Fatalf("孤儿应标 orphan: %+v", rows[1])
	}
}
