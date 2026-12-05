package session

// 节点检查器读面（LoopForge 对标第二波）：清单/全文/404 三分支。

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func nodesSvc(t *testing.T) (*SessionSvc, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.ChainNodeResult{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	if err := db.Create(&model.Session{SessionID: "s1", CaseID: "c1", Entry: "chain", Host: "localhost", Status: model.SessionSucceeded, Creator: "u1"}).Error; err != nil {
		t.Fatalf("建会话失败: %v", err)
	}
	return NewSessionSvc(db, nil, nil), db
}

func TestSessionNodesListAndDetail(t *testing.T) {
	svc, db := nodesSvc(t)
	ctx := context.Background()
	for _, r := range []*model.ChainNodeResult{
		{SessionID: "s1", NodeID: "n2", ChainSlug: "wf/x", Ref: "expert:b", Status: "succeeded", Report: `{"conclusion":"b"}`},
		{SessionID: "s1", NodeID: "n1", ChainSlug: "wf/x", Ref: "expert:a", Status: "succeeded", Report: `{"conclusion":"a"}`},
	} {
		if err := repo.SaveChainNodeResult(ctx, db, r); err != nil {
			t.Fatalf("落节点产物失败: %v", err)
		}
	}

	rows, err := svc.SessionNodes(ctx, "s1")
	if err != nil {
		t.Fatalf("清单失败: %v", err)
	}
	if len(rows) != 2 || rows[0].NodeID != "n1" || rows[1].NodeID != "n2" {
		t.Fatalf("清单应按 node_id 升序: %+v", rows)
	}

	row, err := svc.SessionNode(ctx, "s1", "n2")
	if err != nil {
		t.Fatalf("单节点失败: %v", err)
	}
	if row.NodeID != "n2" || !strings.Contains(row.Report, `"conclusion":"b"`) {
		t.Fatalf("单节点内容失真: %+v", row)
	}
}

func TestSessionNodeNotFoundAndBadInput(t *testing.T) {
	svc, _ := nodesSvc(t)
	ctx := context.Background()

	if _, err := svc.SessionNode(ctx, "s1", "nope"); err == nil || !strings.Contains(err.Error(), "无持久产物") {
		t.Fatalf("无产物应 404 语义: %v", err)
	}
	if _, err := svc.SessionNode(ctx, "s1", "  "); err == nil || !strings.Contains(err.Error(), "node_id 必填") {
		t.Fatalf("空 node_id 应 400 语义: %v", err)
	}
	if _, err := svc.SessionNodes(ctx, "missing"); err == nil {
		t.Fatal("未知会话应报错")
	}
}

func TestSessionNodeEventsRange(t *testing.T) {
	svc, db := nodesSvc(t)
	ctx := context.Background()
	if err := db.AutoMigrate(&model.Event{}); err != nil {
		t.Fatalf("migrate event: %v", err)
	}
	// 三条事件：区间外前后各一条，区间内两条。
	for _, typ := range []string{"before", "inside_a", "inside_b", "after"} {
		if err := db.Create(&model.Event{SessionID: "s1", Type: typ, Level: "info", Payload: repo.MustPayload(nil)}).Error; err != nil {
			t.Fatalf("seed event: %v", err)
		}
	}
	var evs []model.Event
	if err := db.Where("session_id = ?", "s1").Order("id asc").Find(&evs).Error; err != nil {
		t.Fatalf("read events: %v", err)
	}
	insideA, insideB := evs[1].ID, evs[2].ID

	// 有区间：只回区间内事件，after 前向分页。
	if err := repo.SaveChainNodeResult(ctx, db, &model.ChainNodeResult{
		SessionID: "s1", NodeID: "n1", ChainSlug: "wf/x", Ref: "expert:a", Status: "succeeded",
		Report: `{}`, EventIDStart: insideA, EventIDEnd: insideB,
	}); err != nil {
		t.Fatalf("seed result: %v", err)
	}
	got, err := svc.SessionNodeEvents(ctx, "s1", "n1", 0, 500)
	if err != nil {
		t.Fatalf("节点事件失败: %v", err)
	}
	if len(got) != 2 || got[0].Type != "inside_a" || got[1].Type != "inside_b" {
		t.Fatalf("区间过滤失真: %+v", got)
	}
	page, err := svc.SessionNodeEvents(ctx, "s1", "n1", insideA, 500)
	if err != nil || len(page) != 1 || page[0].Type != "inside_b" {
		t.Fatalf("after 分页失真: %+v err=%v", page, err)
	}

	// 历史产物无区间：404 语义，不返回空列表冒充「没有日志」。
	if err := repo.SaveChainNodeResult(ctx, db, &model.ChainNodeResult{
		SessionID: "s1", NodeID: "old", ChainSlug: "wf/x", Ref: "expert:a", Status: "succeeded", Report: `{}`,
	}); err != nil {
		t.Fatalf("seed legacy: %v", err)
	}
	if _, err := svc.SessionNodeEvents(ctx, "s1", "old", 0, 500); err == nil || !strings.Contains(err.Error(), "无事件区间") {
		t.Fatalf("无区间应 404 语义: %v", err)
	}
}
