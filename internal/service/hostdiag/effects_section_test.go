// 诊断包副作用队列段（批次五百二十八，方案 §4.2）。
//
// 两条判据：
//  1. 「积压」与「连续失败」必须分开报——前者是「还有多少事没做完」，后者是
//     「做的事全失败了」。合成一个健康度就会丢掉「队列空但每条都失败」这种故障形态。
//  2. registered=false 必须如实上报：健康行覆盖每个规格（Health 的约定），但
//     「有 worker 刚失败」与「压根没接 worker」只能靠这一列区分——后者永远 0 失败，
//     把它读成「这一类没问题」是误判。
package hostdiag

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/effects"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

func effectsRow(t *testing.T, sec map[string]any, kind string) map[string]any {
	t.Helper()
	rows, ok := sec["kinds"].([]map[string]any)
	if !ok {
		t.Fatalf("kinds 段类型不符: %T", sec["kinds"])
	}
	for _, row := range rows {
		if k, _ := row["kind"].(string); k == kind {
			return row
		}
	}
	t.Fatalf("诊断段缺 kind=%s", kind)
	return nil
}

func TestEffectsSectionSeparatesBacklogFromFailures(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Effect{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	q := effects.New(effects.Options{DB: db, Lease: time.Minute})
	if err := q.Register(effects.KindPush, func(context.Context, effects.Effect) error {
		return errors.New("网关 502")
	}); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(ctx, effects.KindPush, "session:s1:final", map[string]string{"markdown": "卡"}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.RunOnce(ctx, effects.KindPush, 1); err != nil {
		t.Fatal(err)
	}
	// 另塞一条到期的 delivery：它是「有积压、有人认领」，但**没注册执行器**——
	// 与 push 的「有积压、刚失败」是两种完全不同的状态，诊断面必须能分开。
	if err := repo.EnqueueEffect(ctx, db, effects.KindDelivery, "d1", "p"); err != nil {
		t.Fatal(err)
	}

	svc := NewDiagSvc(db, "v")
	svc.SetEffects(q)
	sec := svc.effectsSection(ctx)
	if v, _ := sec["alert_after"].(int); v != effects.DefaultAlertAfter {
		t.Fatalf("alert_after 应如实上报: %v", sec["alert_after"])
	}

	push := effectsRow(t, sec, effects.KindPush)
	if push["pending"].(int) != 1 {
		t.Fatalf("push 应有 1 条积压: %+v", push)
	}
	if push["due"].(int) != 0 {
		t.Fatalf("失败已退避 ⇒ due 必须为 0（否则「到期」这个词就没意义）: %+v", push)
	}
	if push["dead_letter"].(int) != 0 {
		t.Fatalf("未到上限不该算死信: %+v", push)
	}
	if push["registered"] != true {
		t.Fatalf("push 已注册执行器: %+v", push)
	}
	if push["consecutive_failures"].(int) != 1 {
		t.Fatalf("连续失败数应为 1: %+v", push)
	}
	if push["alerting"] != false {
		t.Fatalf("未达阈值不该告警: %+v", push)
	}
	if push["delivered"].(int) != 0 {
		t.Fatalf("delivered 应为 0: %+v", push)
	}

	delivery := effectsRow(t, sec, effects.KindDelivery)
	if delivery["pending"].(int) != 1 || delivery["due"].(int) != 1 {
		t.Fatalf("delivery 应是 1 条到期积压: %+v", delivery)
	}
	if delivery["registered"] != false {
		t.Fatalf("未注册执行器必须如实报 false: %+v", delivery)
	}
	// 未注册的 kind 也会有健康行（Health 覆盖每个规格），但**注册状态**必须如实为
	// false——它是这两个 kind 唯一可靠的区分字段：一个有 worker 刚失败，一个压根没 worker。
	if delivery["consecutive_failures"].(int) != 0 {
		t.Fatalf("没有 worker 就不该有失败计数: %+v", delivery)
	}
}

func TestEffectsSectionWithoutQueue(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Effect{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := repo.EnqueueEffect(ctx, db, effects.KindNotice, "n1", "p"); err != nil {
		t.Fatal(err)
	}
	sec := NewDiagSvc(db, "v").effectsSection(ctx) // 未 SetEffects
	for _, kind := range effects.Kinds() {
		row := effectsRow(t, sec, kind)
		if row["registered"] != false {
			t.Fatalf("%s 未装配队列时 registered 必须为 false: %+v", kind, row)
		}
	}
	notice := effectsRow(t, sec, effects.KindNotice)
	if notice["pending"].(int) != 1 || notice["due"].(int) != 1 {
		t.Fatalf("库内统计与队列装配无关，必须照报: %+v", notice)
	}
}

// ===== 批次五百四十一：认领失败必须与执行失败分开上报 =====

// injectEffectReadFault 只让「读副作用行」的查询失败（模拟库不可用）。与
// internal/effects 的同名辅助同款：按 Dest 类型判而不是按表名——Before("gorm:query")
// 阶段 Statement.Table 可能还没定下来，按表名判会静默不命中（用例于是假绿）。
func injectEffectReadFault(t *testing.T, db *gorm.DB) *atomic.Bool {
	t.Helper()
	on := &atomic.Bool{}
	on.Store(true)
	want := reflect.TypeOf(&[]model.Effect{})
	if err := db.Callback().Query().Before("gorm:query").Register("test:claim-fault-hostdiag", func(d *gorm.DB) {
		if d.Statement != nil && reflect.TypeOf(d.Statement.Dest) == want && on.Load() {
			d.AddError(errors.New("注入的读故障: connection refused"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	return on
}

// 认领失败（库读不出到期行）必须在诊断面上有独立的列：库挂掉的整段时间里
// consecutive_failures 恒为 0（压根没执行），**故障越严重指标越正常**——不把
// claim_failures 摆出来，「队列停摆」只能靠人去读日志发现。
func TestEffectsSectionReportsClaimFailures(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Effect{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	q := effects.New(effects.Options{DB: db, Lease: time.Minute, AlertAfter: 3})
	if err := q.Register(effects.KindPush, func(context.Context, effects.Effect) error { return nil }); err != nil {
		t.Fatal(err)
	}
	fault := injectEffectReadFault(t, db)
	for i := 0; i < 3; i++ {
		if _, err := q.RunOnce(ctx, effects.KindPush, 1); err == nil {
			t.Fatalf("第 %d 次认领应报错", i+1)
		}
	}
	svc := NewDiagSvc(db, "v")
	svc.SetEffects(q)
	push := effectsRow(t, svc.effectsSection(ctx), effects.KindPush)
	if push["claim_failures"].(int) != 3 {
		t.Fatalf("连续认领失败数应如实上报 3: %+v", push)
	}
	if push["claim_alerting"] != true {
		t.Fatalf("达阈值应报 claim_alerting=true: %+v", push)
	}
	if e, _ := push["last_claim_error"].(string); e == "" {
		t.Fatalf("必须带最近一次认领失败原因: %+v", push)
	}
	// 关键对照：执行侧指标在故障期间是**正常**的。这正是必须单列的理由。
	if push["consecutive_failures"].(int) != 0 || push["alerting"] != false {
		t.Fatalf("认领失败不得计入执行侧指标: %+v", push)
	}

	// 恢复：状态列归零，但最近一次原因保留（它是历史，不是当前状态——三列必须一起读）。
	fault.Store(false)
	if _, err := q.RunOnce(ctx, effects.KindPush, 1); err != nil {
		t.Fatalf("恢复后认领应成功: %v", err)
	}
	push = effectsRow(t, svc.effectsSection(ctx), effects.KindPush)
	if push["claim_failures"].(int) != 0 || push["claim_alerting"] != false {
		t.Fatalf("认领成功后状态列必须归零: %+v", push)
	}
	if e, _ := push["last_claim_error"].(string); e == "" {
		t.Fatalf("恢复后应保留最近一次认领失败原因（历史不是状态）: %+v", push)
	}
}

// ===== 批次五百四十三：记账写失败必须与执行失败分开上报 =====

// 送达成功但删行写不进去时，delivered 照涨是对的（送达真的发生了），pending 也照涨
// （行还在）——于是「同一张卡会重复送达」这件事在任何一列上都看不出来。
func TestEffectsSectionReportsStateWriteFailures(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Effect{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	q := effects.New(effects.Options{DB: db, Lease: time.Minute})
	if err := q.Register(effects.KindPush, func(context.Context, effects.Effect) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(ctx, effects.KindPush, "session:s1:final", map[string]string{"m": "卡"}); err != nil {
		t.Fatal(err)
	}
	on := &atomic.Bool{}
	on.Store(true)
	if err := db.Callback().Delete().Before("gorm:delete").Register("test:statewrite-hostdiag", func(d *gorm.DB) {
		if on.Load() {
			d.AddError(errors.New("注入的写故障: database is locked"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := db.Model(&model.Effect{}).Where("1 = 1").
			UpdateColumn("not_before", time.Now().Add(-time.Second)).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := q.RunOnce(ctx, effects.KindPush, 1); err != nil {
			t.Fatal(err)
		}
	}
	svc := NewDiagSvc(db, "v")
	svc.SetEffects(q)
	push := effectsRow(t, svc.effectsSection(ctx), effects.KindPush)
	if push["state_write_failures"].(int) != 2 {
		t.Fatalf("记账写失败数应如实上报 2: %+v", push)
	}
	if e, _ := push["last_state_error"].(string); e == "" {
		t.Fatalf("必须带最近一次记账失败原因: %+v", push)
	}
	if push["delivered"].(int) != 2 {
		t.Fatalf("两次都送达了，delivered 必须是 2（送达与记账是两件事）: %+v", push)
	}
	if push["pending"].(int) != 1 {
		t.Fatalf("删行没成 ⇒ 行还在，这正是下轮重跑的来源: %+v", push)
	}
	if push["consecutive_failures"].(int) != 0 || push["alerting"] != false {
		t.Fatalf("记账写失败不得计入执行失败: %+v", push)
	}

	// 写恢复：计数清零（历史原因保留）。
	on.Store(false)
	if err := db.Model(&model.Effect{}).Where("1 = 1").
		UpdateColumn("not_before", time.Now().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := q.RunOnce(ctx, effects.KindPush, 1); err != nil {
		t.Fatal(err)
	}
	push = effectsRow(t, svc.effectsSection(ctx), effects.KindPush)
	if push["state_write_failures"].(int) != 0 {
		t.Fatalf("成功写后计数必须归零: %+v", push)
	}
	if e, _ := push["last_state_error"].(string); e == "" {
		t.Fatalf("恢复后应保留最近一次原因（历史不是状态）: %+v", push)
	}
}
