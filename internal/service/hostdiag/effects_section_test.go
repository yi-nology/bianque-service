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
	"testing"
	"time"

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
