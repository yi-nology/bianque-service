package scheduler

// 批次二百五十二 悬空回落检查单测：在册=零事件快路径、悬空=warn 事件显形带
// 回落模型名、probe 未接线静默（测试直构零漂移）。

import (
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/yi-nology/agent-harness/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func fallbackDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.Event{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestCheckModelProfileFallback(t *testing.T) {
	db := fallbackDB(t)

	// 悬空：warn 事件 + payload 含档案名与缺省链名。
	s := New(contract.Deps{DB: db, Bus: eventbus.New(), ModelProbe: func(p string) (bool, string) {
		return false, "default-m"
	}})
	s.Adjudicator().CheckModelProfileFallback(&model.Session{SessionID: "mf1", CaseID: "c1", ModelProfile: "gold"})
	var evs []model.Event
	db.Where("session_id = ? AND type = ?", "mf1", eventbus.EventModelFallback).Find(&evs)
	if len(evs) != 1 || evs[0].Level != "warn" {
		t.Fatalf("悬空应落一条 warn 事件: %+v", evs)
	}
	if !strings.Contains(string(evs[0].Payload), "gold") || !strings.Contains(string(evs[0].Payload), "default-m") {
		t.Fatalf("事件载荷应含档案与回落链名: %s", evs[0].Payload)
	}

	// 在册：零事件快路径。
	s2 := New(contract.Deps{DB: db, Bus: eventbus.New(), ModelProbe: func(p string) (bool, string) { return true, "" }})
	s2.Adjudicator().CheckModelProfileFallback(&model.Session{SessionID: "mf2", CaseID: "c1", ModelProfile: "gold"})
	var n int64
	db.Model(&model.Event{}).Where("session_id = ?", "mf2").Count(&n)
	if n != 0 {
		t.Fatalf("在册应零事件: %d", n)
	}

	// 未选模/probe 未接线：静默不炸。
	s3 := New(contract.Deps{DB: db, Bus: eventbus.New()})
	s3.Adjudicator().CheckModelProfileFallback(&model.Session{SessionID: "mf3", ModelProfile: "gold"})
	s3.Adjudicator().CheckModelProfileFallback(&model.Session{SessionID: "mf3"})
	db.Model(&model.Event{}).Where("session_id = ?", "mf3").Count(&n)
	if n != 0 {
		t.Fatalf("probe 未接线应静默: %d", n)
	}

	// ModelProfileKnown：probe nil=从宽（写面校验语义）。
	if !s3.ModelProfileKnown("anything") {
		t.Fatal("probe 未接线应放行")
	}
	if s.ModelProfileKnown("gold") {
		t.Fatal("悬空档案 known 应为 false")
	}
}
