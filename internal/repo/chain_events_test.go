package repo

// 链节点状态事件投影（M3-C1）：最近状态覆盖、path 回落、坏载荷忽略、跨会话隔离。

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/yi-nology/goagent-kernel/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func chainEventDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.EngineEvent{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	return db
}

func TestLatestChainNodeStates(t *testing.T) {
	db := chainEventDB(t)
	ins := func(sessionID, payload string) {
		t.Helper()
		if err := db.Create(&model.EngineEvent{
			SessionID: sessionID, Type: eventbus.EventChainNode, Payload: payload, OccurredAt: time.Now(),
		}).Error; err != nil {
			t.Fatalf("插事件失败: %v", err)
		}
	}
	ins("s1", `{"chain":"workflow/custom/demo","node_id":"a","status":"running"}`)
	ins("s1", `{"chain":"workflow/custom/demo","node_id":"a","status":"succeeded"}`)
	ins("s1", `{"chain":"workflow/custom/demo","path":"2/then/0","status":"skipped"}`)
	ins("s1", `{"chain":"workflow/custom/demo","node_id":"b","status":"failed"}`)
	ins("s1", `not-json`)
	ins("s2", `{"chain":"workflow/custom/other","node_id":"a","status":"failed"}`)

	states, chain, err := LatestChainNodeStates(context.Background(), db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if chain != "workflow/custom/demo" {
		t.Fatalf("chain=%q", chain)
	}
	if states["a"] != "succeeded" {
		t.Fatalf("a 应取最近状态 succeeded: %v", states)
	}
	if states["2/then/0"] != "skipped" {
		t.Fatalf("path 回落后应入表: %v", states)
	}
	if states["b"] != "failed" {
		t.Fatalf("b=failed: %v", states)
	}
	if _, ok := states["c"]; ok {
		t.Fatalf("无事件节点不应出现: %v", states)
	}
}
