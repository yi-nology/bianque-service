package repo

// 队列事务的租户作用域回归（2026-12-05 实弹）：busyRetry 曾用裸 db.Transaction
// ⇒ 事务 ctx 为空 ⇒ gormx/tenant 谓词落 default 桶 ⇒ 有租户声明的队列准入/接管
// 更新恒零行（InjectInput 报 4092「会话状态连续变化」）。

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/oekit/gormx/tenant"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestBusyRetryKeepsTenantScope(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}); err != nil {
		t.Fatal(err)
	}
	EnableCreatorScope(db)
	ctx := tenant.NewContext(context.Background(), "admin")
	if err := db.WithContext(ctx).Create(&model.Session{
		SessionID: "s1", CaseID: "c1", Status: model.SessionRunning, Creator: "admin",
	}).Error; err != nil {
		t.Fatal(err)
	}
	ok, err := AdmitSessionInputGuarded(ctx, db, "s1", "排队文本", "admin",
		[]string{model.SessionCreated, model.SessionRunning, model.SessionWaitingApproval})
	if err != nil || !ok {
		t.Fatalf("带租户声明的队列准入应命中, ok=%v err=%v", ok, err)
	}
	rows, err := ListAdmittedInputs(ctx, db, "s1")
	if err != nil || len(rows) != 1 {
		t.Fatalf("应落 1 条 admitted 行, got=%d err=%v", len(rows), err)
	}
	// 接管路径同走 busyRetry：条件迁移也必须落在同一租户桶里。
	if ok, err := TakeoverSessionInput(ctx, db, "s1", "接管文本", "admin"); err != nil || !ok {
		t.Fatalf("带租户声明的接管应命中, ok=%v err=%v", ok, err)
	}
}
