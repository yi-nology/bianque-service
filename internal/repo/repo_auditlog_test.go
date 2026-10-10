// repo_auditlog 单测（批次二百六十六）：哈希链追加/校验/篡改显形/游标取批/清扫。
package repo

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func openAuditDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	// :memory: 库随连接生灭——钉单连接（repo_user_test 同款纪律）。
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.AuditLog{}, &model.Setting{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func appendRow(t *testing.T, db *gorm.DB, action, actor string) *model.AuditLog {
	t.Helper()
	row := &model.AuditLog{Ts: NormalizeAuditTs(time.Now()), Actor: actor, Action: action,
		ResourceType: "setting", ResourceID: "k", Detail: []byte(`{"a":1}`)}
	if err := AppendAuditLog(context.Background(), db, row); err != nil {
		t.Fatal(err)
	}
	return row
}

func TestAuditChainAppendAndVerify(t *testing.T) {
	db := openAuditDB(t)
	ctx := context.Background()
	r1 := appendRow(t, db, "settings.governance.update", "admin")
	r2 := appendRow(t, db, "credential.create", "admin")
	r3 := appendRow(t, db, "approval.settle", "boss")

	if r1.PrevHash != AuditGenesisHash {
		t.Fatalf("首行 PrevHash 应为创世锚: %s", r1.PrevHash)
	}
	if r2.PrevHash != r1.Hash || r3.PrevHash != r2.Hash {
		t.Fatal("链衔接应逐行指向前行哈希")
	}
	if r1.ID == 0 || r3.ID <= r2.ID {
		t.Fatal("ID 应单调递增")
	}

	res, err := VerifyAuditChain(ctx, db, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK || res.Checked != 3 {
		t.Fatalf("完整链应校验通过: %+v", res)
	}

	// 时间归一：落库读回应与哈希输入一致（微秒截断在双方言下可复算）。
	var back model.AuditLog
	if err := db.First(&back, r2.ID).Error; err != nil {
		t.Fatal(err)
	}
	if AuditHashOf(AuditCanonical(&back)) != back.Hash {
		t.Fatal("读回复算哈希应一致（canonical 稳定性）")
	}
}

func TestAuditChainTamperDetect(t *testing.T) {
	db := openAuditDB(t)
	ctx := context.Background()
	appendRow(t, db, "a1", "admin")
	r2 := appendRow(t, db, "a2", "admin")
	appendRow(t, db, "a3", "admin")

	// 篡改内容（不改哈希）：行哈希不匹配显形。
	if err := db.Model(&model.AuditLog{}).Where("id = ?", r2.ID).
		Update("detail", `{"a":999}`).Error; err != nil {
		t.Fatal(err)
	}
	res, err := VerifyAuditChain(ctx, db, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || res.FirstBrokenID != r2.ID {
		t.Fatalf("篡改应显形在 r2: %+v", res)
	}
}

func TestAuditChainRowDeleteDetect(t *testing.T) {
	db := openAuditDB(t)
	ctx := context.Background()
	appendRow(t, db, "a1", "admin")
	r2 := appendRow(t, db, "a2", "admin")
	r3 := appendRow(t, db, "a3", "admin")

	// 整行删除（哈希自洽但链接断裂）：断点显形在后继行。
	if err := db.Delete(&model.AuditLog{}, r2.ID).Error; err != nil {
		t.Fatal(err)
	}
	res, err := VerifyAuditChain(ctx, db, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || res.FirstBrokenID != r3.ID {
		t.Fatalf("删行应显形在 r3 链接断裂: %+v", res)
	}

	// 非创世锚定档（保留清扫截断链头语义）：从 r3 前的锚=r2 已删 → 首行只查自洽。
	res2, err := VerifyAuditChain(ctx, db, r2.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if res2.OK != true || res2.Checked != 1 {
		t.Fatalf("锚行已删应降级为自洽校验: %+v", res2)
	}
}

func TestAuditListAfterAndPrune(t *testing.T) {
	db := openAuditDB(t)
	ctx := context.Background()
	r1 := appendRow(t, db, "a1", "admin")
	appendRow(t, db, "a2", "admin")

	rows, err := ListAuditLogsAfter(ctx, db, r1.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Action != "a2" {
		t.Fatalf("游标取批应只回 r1 之后: %+v", rows)
	}
	maxID, err := MaxAuditID(ctx, db)
	if err != nil || maxID != rows[0].ID {
		t.Fatalf("MaxAuditID 应为链尾: %d %v", maxID, err)
	}

	// 清扫：把 r1 拨到过去，按时间窗删。
	if err := db.Model(&model.AuditLog{}).Where("id = ?", r1.ID).
		Update("ts", time.Now().Add(-72*time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	n, err := DeleteAuditLogsBefore(ctx, db, time.Now().Add(-48*time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("应清扫 1 条: n=%d err=%v", n, err)
	}
}

func TestAuditListFilters(t *testing.T) {
	db := openAuditDB(t)
	ctx := context.Background()
	appendRow(t, db, "credential.create", "alice")
	appendRow(t, db, "credential.delete", "bob")
	appendRow(t, db, "team.create", "alice")

	rows, err := ListAuditLogs(ctx, db, AuditLogFilter{ActionPrefix: "credential."})
	if err != nil || len(rows) != 2 {
		t.Fatalf("action 前缀过滤应 2 条: %d %v", len(rows), err)
	}
	rows, err = ListAuditLogs(ctx, db, AuditLogFilter{Actor: "alice"})
	if err != nil || len(rows) != 2 {
		t.Fatalf("actor 过滤应 2 条: %d %v", len(rows), err)
	}
	rows, err = ListAuditLogs(ctx, db, AuditLogFilter{Actor: "alice", ActionPrefix: "team."})
	if err != nil || len(rows) != 1 {
		t.Fatalf("组合过滤应 1 条: %d %v", len(rows), err)
	}
	if rows[0].Action != "team.create" {
		t.Fatal("应新→旧且命中 team.create")
	}
}
