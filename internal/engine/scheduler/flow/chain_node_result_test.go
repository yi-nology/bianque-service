package flow

// 节点事件区间落库（LoopForge 节点日志面）：窗口快照 + 产物行持久。

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/yi-nology/goagent-kernel/protocol"
)

func TestNodeResultPersistsEventRange(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.Event{}, &model.ChainNodeResult{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	sess := &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionCreated, Host: "h1"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatalf("建会话失败: %v", err)
	}
	// 节点执行前已有一条事件；执行期间再落一条（模拟窗口内事件）。
	if err := db.Create(&model.Event{SessionID: "s1", Type: "before", Level: "info", Payload: repo.MustPayload(nil)}).Error; err != nil {
		t.Fatalf("seed event: %v", err)
	}
	e := newFakeCore(&contract.Deps{DB: db})
	start := e.sessionEventID("s1")
	if start == 0 {
		t.Fatalf("窗口起点应非 0")
	}
	if err := db.Create(&model.Event{SessionID: "s1", Type: "inside", Level: "info", Payload: repo.MustPayload(nil)}).Error; err != nil {
		t.Fatalf("seed inside: %v", err)
	}
	end := e.sessionEventID("s1")
	if end <= start {
		t.Fatalf("窗口终点应大于起点: %d <= %d", end, start)
	}

	rep := &protocol.Report{Conclusion: "ok"}
	e.recordChainNodeResult(sess, "wf/x", "n1", "succeeded", "expert:a", rep, start, end)
	var row model.ChainNodeResult
	if err := db.Where("session_id = ? AND node_id = ?", "s1", "n1").First(&row).Error; err != nil {
		t.Fatalf("读产物失败: %v", err)
	}
	if row.EventIDStart != start || row.EventIDEnd != end {
		t.Fatalf("事件区间落库失真: got [%d,%d] want [%d,%d]", row.EventIDStart, row.EventIDEnd, start, end)
	}
	if row.Report == "" || row.Status != "succeeded" {
		t.Fatalf("产物行内容失真: %+v", row)
	}
}
