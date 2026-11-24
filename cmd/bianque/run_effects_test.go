package main

// 副作用队列告警的事件面出口（批次五百三十，方案 §4.2 缺口收口）。
//
// 判据落在两处：
//
//	映射：死信=error（这条效果被放弃），连续失败=warn（还在重试）——档位决定了它
//	出现在活动流的哪一栏，混在一起「报告卡永远发不出去」就会被当成一次抖动。
//	落库：告警真的变成 bq_event 行。
//
// 为什么必须有落库判据：只测纯函数映射时，「OnAlert 根本没接」仍然全绿——那正是
// 批次五百二十八自己记下的缺口形态（只写日志、没人看得见）。

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/oekit/logx"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/effects"
	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func alertTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Event{}, &model.Effect{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	return db
}

// TestEffectAlertLevel 死信=error，连续失败=warn。
func TestEffectAlertLevel(t *testing.T) {
	dead := effectAlertEvent(effects.Alert{Kind: effects.KindPush, Key: "session:s1:final",
		Reason: effects.AlertDeadLetter, Failures: 6, Parked: 2, LastError: "boom"})
	if dead.Type != events.KindEffectAlert || dead.Level != events.LevelError {
		t.Fatalf("死信应为 effect_alert/error，实得 %s/%s", dead.Type, dead.Level)
	}
	if dead.Payload["effect_id"] != "session:s1:final" || dead.Payload["parked"] != 2 {
		t.Fatalf("载荷必须能定位到具体那条效果: %+v", dead.Payload)
	}
	soft := effectAlertEvent(effects.Alert{Kind: effects.KindPush, Key: "k3",
		Reason: effects.AlertConsecutiveFailures, Failures: 3})
	if soft.Level != events.LevelWarn {
		t.Fatalf("连续失败应为 warn（还在重试），实得 %s", soft.Level)
	}
	if soft.Payload["reason"] != effects.AlertConsecutiveFailures {
		t.Fatalf("原因码必须原样进载荷: %+v", soft.Payload)
	}
}

// TestEffectAlerterWritesSystemEvent 告警真的落 bq_event（平台级、无会话归属）。
func TestEffectAlerterWritesSystemEvent(t *testing.T) {
	db := alertTestDB(t)
	alerter := newEffectAlerter(db, nil, logx.Nop())
	alerter(effects.Alert{Kind: effects.KindPush, Key: "session:s1:final",
		Reason: effects.AlertDeadLetter, Failures: 6, Parked: 1, LastError: "dial tcp: refused"})

	var row model.Event
	if err := db.Order("id desc").First(&row).Error; err != nil {
		t.Fatalf("告警没有落事件行（出口没接上）: %v", err)
	}
	if row.Type != events.KindEffectAlert || row.Level != events.LevelError {
		t.Fatalf("事件类型/档位不符: %s/%s", row.Type, row.Level)
	}
	if row.SessionID != "" {
		t.Fatalf("队列告警是平台级事件，不该挂会话: %q", row.SessionID)
	}
	var p map[string]any
	if err := json.Unmarshal(row.Payload, &p); err != nil {
		t.Fatalf("载荷不是 JSON: %v", err)
	}
	if p["effect_id"] != "session:s1:final" || p["reason"] != effects.AlertDeadLetter {
		t.Fatalf("载荷必须带效果键与原因码: %+v", p)
	}
	if p["last_error"] != "dial tcp: refused" {
		t.Fatalf("载荷必须带错误摘要: %+v", p)
	}
}

// TestEffectAlertClaimFailed 认领失败=队列级故障：档位必须与死信同为 error，且 key 为空。
//
// 判据为什么在意 key 空：认领失败读不出「有哪些行」，消费方若把空 key 当缺陷去补，
// 就会给这个事件硬凑一个假的单条归因——那比不报更糟。
func TestEffectAlertClaimFailed(t *testing.T) {
	ev := effectAlertEvent(effects.Alert{Kind: effects.KindPush,
		Reason: effects.AlertClaimFailed, Failures: 3, LastError: "database is locked"})
	if ev.Type != events.KindEffectAlert || ev.Level != events.LevelError {
		t.Fatalf("认领失败应为 error 档（整类卡停摆，比单条死信影响面更大）: %s/%s", ev.Type, ev.Level)
	}
	if ev.Payload["reason"] != effects.AlertClaimFailed {
		t.Fatalf("原因码必须原样进载荷: %+v", ev.Payload)
	}
	if k, ok := ev.Payload["effect_id"]; !ok || k != "" {
		t.Fatalf("认领失败无单条 key，必须是空串而不是省略: %+v", ev.Payload)
	}
	if ev.Payload["failures"] != 3 {
		t.Fatalf("连续认领失败次数必须进载荷: %+v", ev.Payload)
	}
}

// TestEffectAlertClaimFailedLandsAsEvent 端到端：库读不出来 ⇒ 队列治理 ⇒ 事件行。
//
// 这是本轮缺口的**原始形态**：认领失败只写一行 WARN，事件面一无所知。只测映射
// （上一条）证明不了这条链接上了——「声明了但没接执行体」是本仓的老坑。
func TestEffectAlertClaimFailedLandsAsEvent(t *testing.T) {
	db := alertTestDB(t)
	q := effects.New(effects.Options{DB: db, Lease: time.Minute, AlertAfter: 2,
		OnAlert: newEffectAlerter(db, nil, logx.Nop())})
	if err := q.Register(effects.KindPush, func(context.Context, effects.Effect) error { return nil }); err != nil {
		t.Fatal(err)
	}
	// 只让「读副作用行」这一条查询失败（模拟库不可用），其余查询不受影响。
	want := reflect.TypeOf(&[]model.Effect{})
	if err := db.Callback().Query().Before("gorm:query").Register("test:claim-fault", func(d *gorm.DB) {
		if d.Statement != nil && reflect.TypeOf(d.Statement.Dest) == want {
			d.AddError(errors.New("database is locked"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := q.RunOnce(context.Background(), effects.KindPush, 1); err == nil {
			t.Fatalf("第 %d 次认领应报错", i+1)
		}
	}
	var rows []model.Event
	if err := db.Where("type = ?", events.KindEffectAlert).Find(&rows).Error; err != nil {
		t.Fatalf("查事件失败: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("认领失败达阈值应落 1 条事件，实得 %d 条（治理没接上事件面？）", len(rows))
	}
	var pl map[string]any
	if err := json.Unmarshal(rows[0].Payload, &pl); err != nil {
		t.Fatalf("载荷不是 JSON: %v", err)
	}
	if pl["reason"] != effects.AlertClaimFailed || pl["kind"] != effects.KindPush {
		t.Fatalf("载荷必须带原因码与 kind: %+v", pl)
	}
	if rows[0].Level != events.LevelError {
		t.Fatalf("落库档位应为 error: %s", rows[0].Level)
	}
}

// TestEffectAlertStateWriteFailed 记账写失败=队列账本坏了：error 档，且必须带得住
// 是哪一条效果（与认领失败不同——那时读不出行，这里明确知道 key）。
func TestEffectAlertStateWriteFailed(t *testing.T) {
	ev := effectAlertEvent(effects.Alert{Kind: effects.KindPush, Key: "session:s1:final",
		Reason: effects.AlertStateWriteFailed, Failures: 3, LastError: "database is locked"})
	if ev.Type != events.KindEffectAlert || ev.Level != events.LevelError {
		t.Fatalf("记账写失败应为 error 档（账本坏了会让后续判断全失真）: %s/%s", ev.Type, ev.Level)
	}
	if ev.Payload["reason"] != effects.AlertStateWriteFailed {
		t.Fatalf("原因码必须原样进载荷: %+v", ev.Payload)
	}
	if ev.Payload["effect_id"] != "session:s1:final" {
		t.Fatalf("记账写失败知道是哪条效果，key 不许丢: %+v", ev.Payload)
	}
}

// TestEffectAlerterEmitsOnQueueAlert 端到端：队列告警 → 装配闭包 → 事件行。
//
// 上一条直接调闭包只能证明闭包本身对；这条从**队列**出发，证明 OnAlert 接的确实是
// 这个闭包（接错/漏接正是这个缺口最常见的形态）。
func TestEffectAlerterEmitsOnQueueAlert(t *testing.T) {
	db := alertTestDB(t)
	q := effects.New(effects.Options{DB: db, Lease: time.Minute, AlertAfter: 1,
		OnAlert: newEffectAlerter(db, nil, logx.Nop())})
	if err := q.Register(effects.KindNotice, func(context.Context, effects.Effect) error {
		return errors.New("boom")
	}); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(context.Background(), effects.KindNotice, "k1", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := q.RunOnce(context.Background(), effects.KindNotice, 1); err != nil {
		t.Fatal(err)
	}
	var rows []model.Event
	if err := db.Where("type = ?", events.KindEffectAlert).Find(&rows).Error; err != nil {
		t.Fatalf("查事件失败: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("一次告警应对应一条事件，实得 %d 条（OnAlert 没接上？）", len(rows))
	}
}
