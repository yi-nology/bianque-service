// bq_memory_atom 数据访问语义（批次八十）：签名去重幂等、supersede 版本链、
// 状态 CAS、召回锚点范围与 subject 聚合。
package repo

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newMemoryTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.MemoryAtom{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	return db
}

func memAtom(kind, subject, assertion, status string) *model.MemoryAtom {
	return &model.MemoryAtom{SubjectKind: model.MemorySubjectHost, Subject: subject,
		Assertion: assertion, Kind: kind, Importance: "medium", Status: status, CreatedBy: "distill"}
}

func TestMemoryCreateSignatureDedup(t *testing.T) {
	db := newMemoryTestDB(t)
	ctx := context.Background()
	a1, created, err := CreateMemoryAtom(ctx, db, memAtom("fact", "h1", "该主机 sdb 盘已更换", model.MemoryAtomActive))
	if err != nil || !created {
		t.Fatalf("首建应成功: created=%v err=%v", created, err)
	}
	// 同语义变体（大小写/空白差异）应命中同签名。
	a2, created, err := CreateMemoryAtom(ctx, db, memAtom("fact", "h1", "  该主机 SDB 盘已更换  ", model.MemoryAtomActive))
	if err != nil {
		t.Fatalf("重复创建不应报错: %v", err)
	}
	if created || a2.ID != a1.ID {
		t.Fatalf("同签名应幂等命中旧行: created=%v gotID=%d wantID=%d", created, a2.ID, a1.ID)
	}
	// kind 不同=不同事实。
	if _, created, _ := CreateMemoryAtom(ctx, db, memAtom("decision", "h1", "该主机 sdb 盘已更换", model.MemoryAtomActive)); !created {
		t.Fatal("kind 不同应是新事实卡")
	}
}

func TestMemorySupersedeChain(t *testing.T) {
	db := newMemoryTestDB(t)
	ctx := context.Background()
	old, _, _ := CreateMemoryAtom(ctx, db, memAtom("fact", "h1", "该主机内核参数未调优", model.MemoryAtomActive))
	next, err := SupersedeMemoryAtom(ctx, db, old.ID,
		memAtom("fact", "h1", "该主机内核参数已于 2026-09-30 调优", model.MemoryAtomActive))
	if err != nil {
		t.Fatalf("更正失败: %v", err)
	}
	got, _ := GetMemoryAtom(ctx, db, old.ID)
	if got.Status != model.MemoryAtomSuperseded || got.SupersededBy == nil || *got.SupersededBy != next.ID {
		t.Fatalf("旧行应 superseded 并指回新行: status=%s by=%v", got.Status, got.SupersededBy)
	}
	// 非-active 旧行更正应拒绝（并发作废竞态守卫）。
	if _, err := SupersedeMemoryAtom(ctx, db, old.ID, memAtom("fact", "h1", "再改一次", model.MemoryAtomActive)); err != ErrMemoryAtomNotFound {
		t.Fatalf("已 superseded 的行不可再更正: err=%v", err)
	}
}

func TestMemoryStatusCAS(t *testing.T) {
	db := newMemoryTestDB(t)
	ctx := context.Background()
	a, _, _ := CreateMemoryAtom(ctx, db, memAtom("fact", "h1", "疑似矛盾事实", model.MemoryAtomNeedsReview))
	if err := SetMemoryAtomStatus(ctx, db, a.ID, model.MemoryAtomActive, model.MemoryAtomDeprecated); err != ErrMemoryAtomNotFound {
		t.Fatalf("CAS 守卫应拒绝非预期源状态: err=%v", err)
	}
	if err := SetMemoryAtomStatus(ctx, db, a.ID, model.MemoryAtomNeedsReview, model.MemoryAtomActive); err != nil {
		t.Fatalf("合法迁移应成功: %v", err)
	}
}

func TestMemoryListActiveScope(t *testing.T) {
	db := newMemoryTestDB(t)
	ctx := context.Background()
	mustCreate(t, ctx, db, memAtom("fact", "h1", "h1 专属事实", model.MemoryAtomActive))
	mustCreate(t, ctx, db, memAtom("fact", "h2", "h2 专属事实", model.MemoryAtomActive))
	platform := memAtom("fact", "", "平台级事实", model.MemoryAtomActive)
	platform.SubjectKind = model.MemorySubjectGlobal
	mustCreate(t, ctx, db, platform)
	g := memAtom("fact", "", "已作废事实", model.MemoryAtomDeprecated)
	g.SubjectKind = model.MemorySubjectGlobal
	g.SubjectKind = model.MemorySubjectGlobal
	mustCreate(t, ctx, db, g)
	rows, err := ListActiveMemoryAtoms(ctx, db, model.MemorySubjectHost, "h1", 100)
	if err != nil {
		t.Fatalf("召回查询失败: %v", err)
	}
	joined := ""
	for _, r := range rows {
		joined += r.Assertion + ";"
	}
	if !strings.Contains(joined, "h1 专属事实") || !strings.Contains(joined, "平台级事实") {
		t.Fatalf("召回应含本机+全局 active: %s", joined)
	}
	if strings.Contains(joined, "h2 专属事实") || strings.Contains(joined, "已作废事实") {
		t.Fatalf("召回不应含他机/非 active: %s", joined)
	}
}

func TestMemorySubjectsAggregate(t *testing.T) {
	db := newMemoryTestDB(t)
	ctx := context.Background()
	mustCreate(t, ctx, db, memAtom("fact", "h1", "事实一", model.MemoryAtomActive))
	mustCreate(t, ctx, db, memAtom("fact", "h1", "事实二", model.MemoryAtomActive))
	mustCreate(t, ctx, db, memAtom("fact", "h1", "存疑事实", model.MemoryAtomNeedsReview))
	rows, err := ListMemorySubjects(ctx, db, 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("聚合应出一行: n=%d err=%v", len(rows), err)
	}
	if rows[0].Active != 2 || rows[0].NeedsReview != 1 || rows[0].Total != 3 {
		t.Fatalf("聚合计数不符: %+v", rows[0])
	}
}

func mustCreate(t *testing.T, ctx context.Context, db *gorm.DB, a *model.MemoryAtom) *model.MemoryAtom {
	t.Helper()
	out, _, err := CreateMemoryAtom(ctx, db, a)
	if err != nil {
		t.Fatalf("建卡失败: %v", err)
	}
	return out
}
