package scheduler

// 节点级重跑计划接线（M3-C1）：事件面完成态 + 当前装配链图 → kernel 计划。

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/yi-nology/goagent-kernel/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/rerun"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func rerunTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.EngineEvent{}, &model.Session{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	return db
}

func chainNodeEvent(t *testing.T, db *gorm.DB, sessionID, nodeID, status string) {
	t.Helper()
	payload := `{"chain":"workflow/custom/demo","node_id":"` + nodeID + `","status":"` + status + `"}`
	if err := db.Create(&model.EngineEvent{
		SessionID: sessionID, Type: eventbus.EventChainNode, Payload: payload, OccurredAt: time.Now(),
	}).Error; err != nil {
		t.Fatalf("插事件失败: %v", err)
	}
}

func TestSchedulerRerunPlan(t *testing.T) {
	db := rerunTestDB(t)
	if err := db.Create(&model.Session{
		SessionID: "s1", CaseID: "c1", Entry: "chain", Host: "localhost", Status: model.SessionSucceeded, Creator: "u1",
	}).Error; err != nil {
		t.Fatalf("建会话失败: %v", err)
	}
	for _, n := range []string{"a", "b", "c"} {
		chainNodeEvent(t, db, "s1", n, "succeeded")
	}
	g := &agents.GraphDef{
		Slug: "workflow/custom/demo", Version: 3,
		Nodes: []agents.GraphNode{{ID: "a"}, {ID: "b"}, {ID: "c"}},
		Edges: []agents.GraphEdge{{From: "a", To: "b"}, {From: "b", To: "c"}},
	}
	s := New(Deps{
		DB: db, Bus: eventbus.New(),
		Chains: map[string]*agents.ChainDef{
			"workflow/custom/demo": {Slug: "workflow/custom/demo", Version: 3, Graph: g},
		},
	})

	p, err := s.RerunPlan(context.Background(), "s1", "b", "force")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Run) != 1 || p.Run[0] != "b" {
		t.Fatalf("force b 应只跑 b: %+v", p)
	}
	if len(p.Skip) != 2 || p.Skip[0] != "a" || p.Skip[1] != "c" {
		t.Fatalf("skip 应含 a,c: %+v", p)
	}

	p, err = s.RerunPlan(context.Background(), "s1", "b", "reopen")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Reopened) != 2 || p.Reopened[0] != "b" || p.Reopened[1] != "c" {
		t.Fatalf("reopen 应级联 b,c: %+v", p)
	}
}

func TestSchedulerRerunPlanErrors(t *testing.T) {
	db := rerunTestDB(t)
	if err := db.Create(&model.Session{
		SessionID: "s1", CaseID: "c1", Entry: "chain", Host: "localhost", Status: model.SessionSucceeded, Creator: "u1",
	}).Error; err != nil {
		t.Fatal(err)
	}
	s := New(Deps{DB: db, Bus: eventbus.New()})
	if _, err := s.RerunPlan(context.Background(), "s1", "a", "force"); err == nil {
		t.Fatal("无 chain_node 事件应报错（不是链会话）")
	}

	chainNodeEvent(t, db, "s1", "a", "succeeded")
	if _, err := s.RerunPlan(context.Background(), "s1", "a", "force"); err == nil {
		t.Fatal("链不在当前装配应报错")
	}

	// 目标图外：链装配好后报可判别的 ErrTargetNotInGraph。
	s2 := New(Deps{DB: db, Bus: eventbus.New(), Chains: map[string]*agents.ChainDef{
		"workflow/custom/demo": {Slug: "workflow/custom/demo", Version: 3, Graph: &agents.GraphDef{
			Slug: "workflow/custom/demo", Version: 3, Nodes: []agents.GraphNode{{ID: "a"}},
		}},
	}})
	if _, err := s2.RerunPlan(context.Background(), "s1", "zzz", "force"); !errors.Is(err, rerun.ErrTargetNotInGraph) {
		t.Fatalf("图外目标应报 ErrTargetNotInGraph: %v", err)
	}
}
