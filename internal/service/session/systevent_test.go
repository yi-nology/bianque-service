package session

import (
	"context"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"github.com/glebarez/sqlite"
	agentkitmcp "github.com/oagentkit/mcpkit/mcp"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"gorm.io/gorm"
)

func TestEmitSystemEvent(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.Event{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	bus := eventbus.New()
	sub, cancel := bus.Subscribe(context.Background())
	defer cancel()

	common.EmitSystemEvent(context.Background(), db, bus, "mcp_pool_error", "warn",
		map[string]any{"server": "ghost", "error": "dial failed"})

	// 落库断言
	var row model.Event
	if err := db.Where("type = ?", "mcp_pool_error").First(&row).Error; err != nil {
		t.Fatalf("事件未落库: %v", err)
	}
	if row.Level != "warn" || row.SessionID != "" {
		t.Fatalf("事件字段不符: level=%s session=%s", row.Level, row.SessionID)
	}
	// 广播断言
	select {
	case ev := <-sub:
		if ev.Type != "mcp_pool_error" || ev.ID != row.ID {
			t.Fatalf("广播事件不符: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("事件未广播")
	}
}

// TestObservablePoolOnErrorEmits 池级接线验证：agentkit Pool 懒建连，Tools 时才拨号；
// 二进制不存在的 server 真实 dial 失败，OnError 回调应落 mcp_pool_error 事件（纯本地路径，CI 可跑）。
func TestObservablePoolOnErrorEmits(t *testing.T) {
	db, _ := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{})
	_ = db.AutoMigrate(&model.Event{})
	bus := eventbus.New()

	pool := agentkitmcp.NewPool(agentkitmcp.ServerConfig{
		Name: "broken", Command: []string{"/nonexistent-mcp-bin-xyz"}, Timeout: time.Second,
	})
	pool.OnError = func(server string, err error) {
		common.EmitSystemEvent(context.Background(), db, bus, eventbus.EventMCPPoolError, "warn",
			map[string]any{"server": server, "error": err.Error()})
	}
	_, _ = pool.Tools(context.Background(), []agentkitmcp.ToolSpec{{Server: "broken", Allow: []string{"x"}}})

	var count int64
	_ = db.Model(&model.Event{}).Where("type = ?", "mcp_pool_error").Count(&count).Error
	if count == 0 {
		t.Fatal("建连失败未产生 mcp_pool_error 事件")
	}
}
