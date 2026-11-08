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
	if dead.Payload["key"] != "session:s1:final" || dead.Payload["parked"] != 2 {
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
	if p["key"] != "session:s1:final" || p["reason"] != effects.AlertDeadLetter {
		t.Fatalf("载荷必须带效果键与原因码: %+v", p)
	}
	if p["last_error"] != "dial tcp: refused" {
		t.Fatalf("载荷必须带错误摘要: %+v", p)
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
