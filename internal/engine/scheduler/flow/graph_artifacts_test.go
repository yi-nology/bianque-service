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

// 依赖门 fail-closed（M4-D 打磨）：声明表读取失败 = 未知 ⇒ 不启动。
func TestArtifactGateFailClosedOnReadError(t *testing.T) {
	eng, sess, db := artifactGateFixture(t)
	if err := db.Migrator().DropTable(&model.ChainArtifactDecl{}); err != nil {
		t.Fatal(err)
	}
	node := gateCondition([]string{"disk.plan"}, nil)
	nst := gateState()
	out := eng.runGraphNodeOnce(context.Background(), sess, nil, nst, node, nil, newGraphVars(), false)
	if out.status != "failed" || !out.blocked || !strings.Contains(out.err.Error(), "依赖门读取失败") {
		t.Fatalf("读失败应 fail-closed 拦截: %+v err=%v", out, out.err)
	}
}

// C+D 联动：子链节点声明产物 → 下游依赖门命中 → 正常执行并登记自己的产物。
func TestSubchainProducesFeedsArtifactGate(t *testing.T) {
	child := defaultConditionChain("workflow/custom/child")
	// 子链节点 id 用 sub1，子图节点 id 用 cc（避免父/子 id 同名混淆）。
	child.Nodes[0].ID = "cc"
	eng, sess, db := subchainFixture(t, child)
	parent := &agents.GraphDef{
		Slug: "workflow/custom/parent", Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{
			{ID: "sub1", Type: agents.GraphNodeChain, Chain: "workflow/custom/child", Produces: []string{"sub.done"}},
			{ID: "c1", Type: agents.GraphNodeCondition,
				Cases: []agents.GraphCase{{ID: agents.GraphCaseDefault}}, Needs: []string{"sub.done"}, Produces: []string{"c1.out"}},
		},
		Edges: []agents.GraphEdge{{From: "sub1", To: "c1"}},
	}
	st := &contract.ChainRunState{ChainSlug: parent.Slug, Input: "x", Graph: true,
		ChainStack: []string{parent.Slug}, Resume: map[string]*repo.ChainResumeNode{}}
	chDef := &agents.ChainDef{Slug: parent.Slug, Version: agents.GraphVersion, Graph: parent}
	if err := eng.execGraph(context.Background(), sess, nil, chDef, st); err != nil {
		t.Fatal(err)
	}
	if st.Aborted != "" {
		t.Fatalf("依赖门应命中而非中止: %s", st.Aborted)
	}
	// 两键都应登记（sub1 的 produces + c1 的 produces）。
	if missing, _ := repo.MissingChainArtifactKeys(context.Background(), db, "s1", []string{"sub.done", "c1.out"}); len(missing) != 0 {
		t.Fatalf("产物声明应级联可见: %v", missing)
	}
	// 事件面：父节点 sub1 与子图 cc（前缀）都应有成功留痕，c1 不应 blocked。
	var evs []model.Event
	db.Where("session_id = ? AND type = ?", "s1", "chain_node").Order("id asc").Find(&evs)
	states := map[string]string{}
	for _, e := range evs {
		var p map[string]any
		_ = json.Unmarshal(e.Payload, &p)
		if id, _ := p["node_id"].(string); id != "" {
			states[id], _ = p["status"].(string)
		}
	}
	if states["sub1"] != "succeeded" || states["c1"] != "succeeded" || states["sub1/cc"] != "succeeded" {
		t.Fatalf("节点状态不符（依赖门不应拦截）: %v", states)
	}
}
