// bq_memory_atom 数据访问语义（批次八十）：签名去重幂等、supersede 版本链、
// 状态 CAS、召回锚点范围与 subject 聚合。
package repo

import (
	"context"
	"strings"
	"testing"
	"time"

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

// TestMemoryRetirePrimitives 两个退役原语（批次五百一十六）的行为面。
//
// 钉的是「谁的合法写」而不是实现：CAS 不匹配必须**连状态带退役字段都不动**
// （只拒一半就会留下「status 还是 active 但 superseded_by 已有值」的脏行，
// 而 Active() 判据看的是两者）；显式退役时刻必须真的落库（零值走 GORM 自增）；
// 不存在的行两个原语都归同一个哨兵。
func TestMemoryRetirePrimitives(t *testing.T) {
	db := newMemoryTestDB(t)
	ctx := context.Background()
	a, _, _ := CreateMemoryAtom(ctx, db, memAtom("fact", "h1", "待退役事实", model.MemoryAtomActive))

	if err := MarkMemoryAtomSuperseded(ctx, db, a.ID, 999, model.MemoryAtomNeedsReview); err != ErrMemoryAtomNotFound {
		t.Fatalf("CAS 不匹配应拒: err=%v", err)
	}
	if got, _ := GetMemoryAtom(ctx, db, a.ID); got.Status != model.MemoryAtomActive || got.SupersededBy != nil {
		t.Fatalf("CAS 拒绝后行不应有任何改动: status=%s by=%v", got.Status, got.SupersededBy)
	}
	if err := MarkMemoryAtomSuperseded(ctx, db, a.ID, 999, model.MemoryAtomActive); err != nil {
		t.Fatalf("合法退役应成功: %v", err)
	}
	if got, _ := GetMemoryAtom(ctx, db, a.ID); got.Status != model.MemoryAtomSuperseded ||
		got.SupersededBy == nil || *got.SupersededBy != 999 {
		t.Fatalf("应 superseded 并指回继任者: status=%s by=%v", got.Status, got.SupersededBy)
	}

	// 零值时刻 ⇒ 不显式写 updated_at（管理面历史口径，见原语注释）。
	b, _, _ := CreateMemoryAtom(ctx, db, memAtom("fact", "h2", "待作废事实", model.MemoryAtomActive))
	if err := MarkMemoryAtomDeprecated(ctx, db, b.ID, model.MemoryAtomActive, time.Time{}); err != nil {
		t.Fatalf("作废应成功: %v", err)
	}
	if got, _ := GetMemoryAtom(ctx, db, b.ID); got.Status != model.MemoryAtomDeprecated {
		t.Fatalf("应 deprecated: %s", got.Status)
	} else if got.UpdatedAt.IsZero() {
		// 零值分支的正确行为是「不显式写、让 GORM 落」，写成「恒写 at」会把 updated_at
		// 落成零时刻——排序与「最近变更」全部失准，且没有任何症状。
		t.Fatal("零值时刻分支不应把 updated_at 写成零时刻")
	}

	// 显式时刻必须落库（取 2020 年，证明不是被 now 顶掉）。
	c, _, _ := CreateMemoryAtom(ctx, db, memAtom("fact", "h3", "带时刻作废", model.MemoryAtomActive))
	at := time.Date(2020, 6, 15, 12, 0, 0, 0, time.UTC)
	if err := MarkMemoryAtomDeprecated(ctx, db, c.ID, "", at); err != nil {
		t.Fatalf("带时刻作废应成功: %v", err)
	}
	if got, _ := GetMemoryAtom(ctx, db, c.ID); got.UpdatedAt.Year() != 2020 {
		t.Fatalf("应落显式退役时刻而不是 now: got=%v want~%v", got.UpdatedAt, at)
	}

	if err := MarkMemoryAtomDeprecated(ctx, db, 987654, "", time.Time{}); err != ErrMemoryAtomNotFound {
		t.Fatalf("不存在的行应报哨兵: %v", err)
	}
	if err := MarkMemoryAtomSuperseded(ctx, db, 987654, 1, ""); err != ErrMemoryAtomNotFound {
		t.Fatalf("不存在的行应报哨兵: %v", err)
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
