package flow

// 子链节点执行（M4-C）：嵌套执行、节点命名空间前缀、聚合报告、环/深度/未装配守卫。

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func subchainFixture(t *testing.T, child *agents.GraphDef) (*Engine, *model.Session, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.CaseStep{}, &model.Event{}, &model.FinalizeOutbox{},
		&model.ChainArtifactDecl{}, &model.Artifact{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	sess := &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionCreated, Host: "h1"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatalf("建会话失败: %v", err)
	}
	deps := &contract.Deps{DB: db, Chains: map[string]*agents.ChainDef{
		child.Slug: {Slug: child.Slug, Version: agents.GraphVersion, Graph: child},
	}}
	return newFakeCore(deps), sess, db
}

func defaultConditionChain(slug string) *agents.GraphDef {
	return &agents.GraphDef{
		Slug: slug, Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{{
			ID: "c1", Type: agents.GraphNodeCondition,
			Cases: []agents.GraphCase{{ID: agents.GraphCaseDefault}},
		}},
	}
}

func parentState() *contract.ChainRunState {
	return &contract.ChainRunState{
		ChainSlug: "workflow/custom/parent", Input: "查磁盘", Graph: true,
		ChainStack: []string{"workflow/custom/parent"},
		Resume:     map[string]*repo.ChainResumeNode{},
	}
}

func TestRunChainNodeNestedAndPrefixed(t *testing.T) {
	eng, sess, db := subchainFixture(t, defaultConditionChain("workflow/custom/child"))
	nst := parentState()
	node := &agents.GraphNode{ID: "sub1", Type: agents.GraphNodeChain, Chain: "workflow/custom/child"}

	rep, err := eng.runChainNode(context.Background(), sess, nil, nst, node)
	if err != nil {
		t.Fatal(err)
	}
	if rep == nil || rep.AgentName != "workflow/custom/child" {
		t.Fatalf("子链聚合报告应由子链 slug 署名: %+v", rep)
	}
	if nst.Last != rep {
		t.Fatal("聚合报告应并入父链 artifacts（nst.Last）")
	}

	// 事件命名空间：子链节点 id 必须带 "sub1/" 前缀，父节点自身 id 不带前缀。
	var evs []model.Event
	if err := db.Where("session_id = ? AND type = ?", "s1", "chain_node").Order("id asc").Find(&evs).Error; err != nil {
		t.Fatal(err)
	}
	ids, chains := map[string]string{}, map[string]string{}
	for _, e := range evs {
		var p map[string]any
		_ = json.Unmarshal(e.Payload, &p)
		id, _ := p["node_id"].(string)
		chain, _ := p["chain"].(string)
		if id != "" {
			ids[id] = fmtStatus(p)
			chains[id] = chain
		}
	}
	if ids["sub1"] == "" {
		t.Fatalf("父节点 sub1 应有执行留痕: %v", ids)
	}
	if ids["sub1/c1"] == "" {
		t.Fatalf("子链节点应以 sub1/ 前缀留痕: %v", ids)
	}
	if chains["sub1/c1"] != "workflow/custom/child" {
		t.Fatalf("子链事件 chain 应为子链 slug: %v", chains)
	}
	if chains["sub1"] != "workflow/custom/parent" {
		t.Fatalf("父节点事件 chain 应为父链 slug: %v", chains)
	}
}

func fmtStatus(p map[string]any) string {
	s, _ := p["status"].(string)
	return s
}

func TestRunChainNodeGuards(t *testing.T) {
	eng, sess, _ := subchainFixture(t, defaultConditionChain("workflow/custom/child"))
	node := &agents.GraphNode{ID: "sub1", Type: agents.GraphNodeChain, Chain: "workflow/custom/child"}

	t.Run("递归环", func(t *testing.T) {
		nst := parentState()
		nst.ChainStack = []string{"workflow/custom/parent", "workflow/custom/child"}
		if _, err := eng.runChainNode(context.Background(), sess, nil, nst, node); err == nil || !strings.Contains(err.Error(), "递归环") {
			t.Fatalf("应报递归环: %v", err)
		}
	})

	t.Run("深度超限", func(t *testing.T) {
		nst := parentState()
		for i := 0; i < agents.GraphSubChainMaxDepth; i++ {
			nst.ChainStack = append(nst.ChainStack, "workflow/custom/x"+strconv.Itoa(i))
		}
		if _, err := eng.runChainNode(context.Background(), sess, nil, nst, node); err == nil || !strings.Contains(err.Error(), "深度超上限") {
			t.Fatalf("应报深度超限: %v", err)
		}
	})

	t.Run("未装配", func(t *testing.T) {
		nst := parentState()
		missing := &agents.GraphNode{ID: "sub1", Type: agents.GraphNodeChain, Chain: "workflow/custom/nope"}
		if _, err := eng.runChainNode(context.Background(), sess, nil, nst, missing); err == nil || !strings.Contains(err.Error(), "不在当前装配") {
			t.Fatalf("应报未装配: %v", err)
		}
	})
}
