package flow

// 产物依赖门（M4-D）：needs 缺失 ⇒ 节点不启动（blocked + 错误策略）；满足 ⇒ 正常执行；
// 成功后 produces 登记（下游依赖门的来源）。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func artifactGateFixture(t *testing.T) (*Engine, *model.Session, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.CaseStep{}, &model.Event{}, &model.FinalizeOutbox{},
		&model.ChainArtifactDecl{}, &model.Artifact{}); err != nil {
		t.Fatal(err)
	}
	sess := &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionCreated, Host: "h1"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	return newFakeCore(&contract.Deps{DB: db}), sess, db
}

func gateState() *contract.ChainRunState {
	return &contract.ChainRunState{ChainSlug: "workflow/custom/t", Input: "x", Graph: true,
		Resume: map[string]*repo.ChainResumeNode{}}
}

func gateCondition(needs, produces []string) *agents.GraphNode {
	return &agents.GraphNode{ID: "n1", Type: agents.GraphNodeCondition,
		Cases: []agents.GraphCase{{ID: agents.GraphCaseDefault}}, Needs: needs, Produces: produces}
}

func TestArtifactGateBlocksUntilSatisfied(t *testing.T) {
	eng, sess, db := artifactGateFixture(t)
	node := gateCondition([]string{"disk.plan"}, []string{"disk.out"})
	vars := newGraphVars()

	// 1) 缺失 ⇒ 不启动：blocked 事件 + 错误策略（condition 缺省 terminate）。
	nst := gateState()
	out := eng.runGraphNodeOnce(context.Background(), sess, nil, nst, node, nil, vars, false)
	if out.status != "failed" || !out.blocked {
		t.Fatalf("应被依赖门拦截: %+v", out)
	}
	if !strings.Contains(nst.Aborted, "依赖产物缺失") {
		t.Fatalf("terminate 策略应写 Aborted: %q", nst.Aborted)
	}
	var evs []model.Event
	db.Where("session_id = ? AND type = ?", "s1", "chain_node").Order("id asc").Find(&evs)
	blocked := false
	for _, e := range evs {
		var p map[string]any
		_ = json.Unmarshal(e.Payload, &p)
		if p["status"] == "blocked" {
			blocked = true
			if _, ok := p["missing"]; !ok {
				t.Fatalf("blocked 事件应带 missing: %v", p)
			}
		}
	}
	if !blocked {
		t.Fatal("应有 status=blocked 的 chain_node 事件")
	}
	// 拦截时不得登记产物（没做不能声明做了）。
	if m, _ := repo.MissingChainArtifactKeys(context.Background(), db, "s1", []string{"disk.out"}); len(m) != 1 {
		t.Fatalf("拦截不应登记 produces: %v", m)
	}

	// 2) 会话产物标题满足 needs（外部产物来源）⇒ 正常执行并登记 produces。
	if err := db.Create(&model.Artifact{ArtifactID: "a1", SessionID: "s1", Kind: "report",
		Title: "disk.plan", CreatedAt: time.Now(), UpdatedAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	nst2 := gateState()
	out2 := eng.runGraphNodeOnce(context.Background(), sess, nil, nst2, node, nil, newGraphVars(), false)
	if out2.status != "succeeded" || out2.blocked {
		t.Fatalf("依赖满足应正常执行: %+v", out2)
	}
	if m, _ := repo.MissingChainArtifactKeys(context.Background(), db, "s1", []string{"disk.out"}); len(m) != 0 {
		t.Fatalf("成功后应登记 produces: %v", m)
	}
}
