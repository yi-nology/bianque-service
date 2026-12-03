package flow

// 请求存档（RequestSnapshot）开关门控与写侧会话保留修剪：关=nil 零开销、落库字段、
// 写侧保留上限。

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// snapshotTestDB 请求存档单测的内存库（与根包 compact 夹具同源）。
func snapshotTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.FinalizeOutbox{}, &model.SessionCompact{}, &model.CaseStep{}, &model.Event{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	return db
}

func TestRequestSnapshotSinkGateAndPrune(t *testing.T) {
	db := snapshotTestDB(t)
	if err := db.AutoMigrate(&model.RequestSnapshot{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sess := &model.Session{SessionID: "s1", CaseID: "c1"}

	// 开关门控：缺省关=nil（runner 侧判 nil 不回调，零开销）。
	off := newFakeCore(&contract.Deps{DB: db})
	if off.requestSnapshotSink(sess, 1, "a") != nil {
		t.Fatal("RequestSnapshot 关闭时 sink 应为 nil")
	}

	s := newFakeCore(&contract.Deps{DB: db, RequestSnapshot: true})
	sink := s.requestSnapshotSink(sess, 7, "specialists/memory-analysis")
	sink("SYSTEM 全文", "QUERY 全文")
	rows, err := repo.ListRequestSnapshots(ctx, db, "s1", 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("应落 1 份存档: n=%d err=%v", len(rows), err)
	}
	if rows[0].Agent != "specialists/memory-analysis" || rows[0].StepID != 7 ||
		rows[0].System != "SYSTEM 全文" || rows[0].Query != "QUERY 全文" ||
		rows[0].Chars != len([]rune("SYSTEM 全文"))+len([]rune("QUERY 全文")) {
		t.Fatalf("存档字段不符: %+v", rows[0])
	}

	// 写侧会话保留修剪：超量写后钳在 repo 侧保留上限（16 份）。
	for i := 0; i < 25; i++ {
		sink("S", "Q")
	}
	rows, _ = repo.ListRequestSnapshots(ctx, db, "s1", 0)
	if len(rows) != 16 {
		t.Fatalf("存档应修剪保留 16 份，得 %d", len(rows))
	}
}
