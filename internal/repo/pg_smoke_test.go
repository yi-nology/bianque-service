package repo_test

// PG 方言 smoke（DONE_CHECKLIST 4.4）：BQ_PG_DSN 设置时对真 PostgreSQL 验证
// AutoMigrate + 条件 UPDATE + 一次性核销语义。默认跳过。

import (
	"context"
	"os"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func TestPostgresDialectSmoke(t *testing.T) {
	dsn := testDSN()
	if dsn == "" {
		t.Skip("BQ_PG_DSN 未设置，跳过 PG smoke")
	}
	db, err := openPostgres(dsn)
	if err != nil {
		t.Fatalf("连 PG 失败: %v", err)
	}
	ctx := context.Background()
	if err := repo.Migrate(ctx, db); err != nil {
		t.Fatalf("AutoMigrate 失败: %v", err)
	}

	sess := &model.Session{SessionID: "sess-pg-smoke", CaseID: "0908-pg01", Entry: "incident", Status: "created"}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatalf("插入会话失败: %v", err)
	}
	// 条件 UPDATE：命中一次
	if ok, err := repo.UpdateSessionStatus(ctx, db, sess.SessionID, "created", "running"); err != nil || !ok {
		t.Fatalf("首次条件迁移应命中: ok=%v err=%v", ok, err)
	}
	// 再迁移同前置态：零行（竞态守卫语义在 PG 下成立）
	if ok, err := repo.UpdateSessionStatus(ctx, db, sess.SessionID, "created", "running"); err != nil || ok {
		t.Fatalf("重复迁移应零行: ok=%v err=%v", ok, err)
	}
}

func openPostgres(dsn string) (*gorm.DB, error) {
	return gorm.Open(postgres.Open(dsn), &gorm.Config{})
}

func testDSN() string { return os.Getenv("BQ_PG_DSN") }
