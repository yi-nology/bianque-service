package session

// 节点级重跑执行面（M3-C2）：计划→种子锚点→重开会话→同输入再跑。

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/yi-nology/goagent-kernel/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

func rerunSvc(t *testing.T) (*SessionSvc, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.Event{}, &model.SessionInput{},
		&model.ChainResume{}, &model.ChainNodeResult{}, &model.SessionCompact{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	slug := "workflow/custom/demo"
	g := &agents.GraphDef{
		Slug: slug, Version: 3,
		Nodes: []agents.GraphNode{{ID: "a"}, {ID: "b"}, {ID: "c"}},
		Edges: []agents.GraphEdge{{From: "a", To: "b"}, {From: "b", To: "c"}},
	}
	sched := scheduler.New(scheduler.Deps{DB: db, Bus: eventbus.New(), Chains: map[string]*agents.ChainDef{
		slug: {Slug: slug, Version: 3, Graph: g},
	}})
	return NewSessionSvc(db, sched, nil), db
}

func seedRerunSession(t *testing.T, db *gorm.DB, status string) {
	t.Helper()
	if err := db.Create(&model.Session{
		SessionID: "s1", CaseID: "c1", Entry: "chain", Host: "localhost", Status: status, Creator: "u1",
		PinnedExpert: "workflow/custom/demo",
	}).Error; err != nil {
		t.Fatalf("建会话失败: %v", err)
	}
	ev := func(typ, payload string) {
		if err := db.Create(&model.Event{
			SessionID: "s1", Type: typ, Payload: []byte(payload), CreatedAt: time.Now(),
		}).Error; err != nil {
			t.Fatalf("插事件失败: %v", err)
		}
	}
	for _, n := range []string{"a", "b", "c"} {
		ev(eventbus.EventChainNode, `{"chain":"workflow/custom/demo","node_id":"`+n+`","status":"succeeded"}`)
	}
	ev(eventbus.EventUserInput, `{"text":"磁盘满了，帮我排查"}`)
	for _, n := range []string{"a", "b", "c"} {
		if err := repo.SaveChainNodeResult(context.Background(), db, &model.ChainNodeResult{
			SessionID: "s1", NodeID: n, ChainSlug: "workflow/custom/demo",
			Ref: "platform/kylin", Report: `{"agent_name":"platform/kylin"}`, Status: "succeeded",
			UpdatedAt: time.Now(),
		}); err != nil {
			t.Fatalf("种子节点产物失败: %v", err)
		}
	}
}

func TestRerunNodeForceSeedsSkipAndReopens(t *testing.T) {
	svc, db := rerunSvc(t)
	seedRerunSession(t, db, model.SessionSucceeded)

	plan, err := svc.RerunNode(context.Background(), "s1", "b", "force", identity.Viewer{Identity: "u1", Role: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Run) != 1 || plan.Run[0] != "b" {
		t.Fatalf("force b 应只跑 b: %+v", plan)
	}
	// 会话已重开。
	sess, err := repo.GetSession(context.Background(), db, "s1")
	if err != nil || sess.Status != model.SessionCreated {
		t.Fatalf("会话应回到 created: %+v err=%v", sess, err)
	}
	// 锚点种子=Skip∩产物（a,c），不含被重跑的 b。
	row, err := repo.GetChainResume(context.Background(), db, "s1")
	if err != nil || row == nil {
		t.Fatalf("应种下续跑锚点: %v", err)
	}
	nodes := repo.ChainResumeNodes(row)
	if len(nodes) != 2 || nodes[0].Path != "a" || nodes[1].Path != "c" {
		t.Fatalf("锚点只应含 a,c: %+v", nodes)
	}
	if row.InputSHA == "" || row.ChainSlug != "workflow/custom/demo" {
		t.Fatalf("锚点身份不完整: %+v", row)
	}
	// 准入行已落（同输入触发新一轮）。
	var ins []model.SessionInput
	if err := db.Where("session_id = ?", "s1").Find(&ins).Error; err != nil || len(ins) != 1 {
		t.Fatalf("应有一条准入输入: %v %v", ins, err)
	}
	if ins[0].Content != "磁盘满了，帮我排查" || ins[0].Status != repo.InputAdmitted {
		t.Fatalf("准入行内容/状态不符: %+v", ins[0])
	}
}

func TestRerunNodeReopenCascades(t *testing.T) {
	svc, db := rerunSvc(t)
	seedRerunSession(t, db, model.SessionSucceeded)
	plan, err := svc.RerunNode(context.Background(), "s1", "b", "reopen", identity.Viewer{Identity: "u1", Role: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Reopened) != 2 || plan.Reopened[0] != "b" || plan.Reopened[1] != "c" {
		t.Fatalf("reopen 应级联 b,c: %+v", plan)
	}
	row, _ := repo.GetChainResume(context.Background(), db, "s1")
	nodes := repo.ChainResumeNodes(row)
	if len(nodes) != 1 || nodes[0].Path != "a" {
		t.Fatalf("reopen b 后只应复用 a: %+v", nodes)
	}
}

func TestRerunNodeRejects(t *testing.T) {
	// 非终态：拒绝。
	svc, db := rerunSvc(t)
	seedRerunSession(t, db, model.SessionRunning)
	if _, err := svc.RerunNode(context.Background(), "s1", "b", "force", identity.Viewer{Identity: "u1", Role: "admin"}); err == nil {
		t.Fatal("运行中会话应拒绝节点重跑")
	}

	// 未知运行态：内核阻塞 ⇒ 拒绝，且不产生锚点/准入行副作用。
	svc2, db2 := rerunSvc(t)
	seedRerunSession(t, db2, "aborted")
	if _, err := svc2.RerunNode(context.Background(), "s1", "b", "force", identity.Viewer{Identity: "u1", Role: "admin"}); err == nil {
		t.Fatal("未知状态应被计划面阻塞")
	}
	if row, _ := repo.GetChainResume(context.Background(), db2, "s1"); row != nil {
		t.Fatalf("阻塞时不应写锚点: %+v", row)
	}
	var n int64
	db2.Model(&model.SessionInput{}).Where("session_id = ?", "s1").Count(&n)
	if n != 0 {
		t.Fatalf("阻塞时不应准入输入, got %d", n)
	}
}
