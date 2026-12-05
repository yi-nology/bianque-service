package session

// 审批节点级退回重跑（#26）单测：驳回当前 chain_gate + 以目标节点续跑锚点 + 队列新输入。

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/oekit/pkg/encoding"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/approval"
)

func reworkFixture(t *testing.T) (*SessionSvc, *approval.ApprovalSvc, *gorm.DB, string, *model.Session) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}, &model.Event{}, &model.CaseStep{}, &model.Approval{},
		&model.SessionInput{}, &model.ChainResume{}, &model.ChainNodeResult{}); err != nil {
		t.Fatal(err)
	}
	slug := "workflow/custom/rework"
	graph := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{
			{ID: "n1", Type: agents.GraphNodeAgent, Title: "n1", Instruction: "x"},
			{ID: "n2", Type: agents.GraphNodeApproval, Title: "n2", Prompt: "gate"},
			{ID: "n3", Type: agents.GraphNodeAgent, Title: "n3", Instruction: "y"},
		},
		Edges: []agents.GraphEdge{{From: "n1", To: "n2"}, {From: "n2", To: "n3"}},
	}
	sched := scheduler.New(scheduler.Deps{DB: db, Bus: eventbus.New(),
		Chains: map[string]*agents.ChainDef{slug: {Slug: slug, Graph: graph}}})
	approvals := approval.NewApprovalSvc(db, eventbus.New(), time.Minute, "test-secret")
	sessions := NewSessionSvc(db, sched, approvals)
	approvals.SetReworkFunc(sessions.ReworkApproval)

	ctx := context.Background()
	sess := &model.Session{SessionID: "s1", CaseID: "c1", Entry: "chain", Status: model.SessionWaitingApproval}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	step := &model.CaseStep{CaseID: "c1", SessionID: "s1", Seq: 1, AgentSlug: slug,
		StepType: "approval", Status: "waiting_approval"}
	if err := db.Create(step).Error; err != nil {
		t.Fatal(err)
	}
	plan := &protocol.Report{AgentName: slug, Domain: "人工闸门", Conclusion: "gate", RequestType: "chain_gate"}
	aid, err := approvals.Submit(ctx, sess, step, plan, 1, nil)
	if err != nil {
		t.Fatalf("提审失败: %v", err)
	}
	// 输入事件 + 已执行节点事件/产物（n1 完成，n2 闸门等待）。
	now := time.Now()
	mk := func(typ string, payload map[string]any) {
		if err := db.Create(&model.Event{SessionID: "s1", CaseID: "c1", Type: typ, Level: "info",
			Payload: repo.MustPayload(payload), CreatedAt: now}).Error; err != nil {
			t.Fatal(err)
		}
	}
	mk(eventbus.EventUserInput, map[string]any{"text": "原始输入"})
	mk(eventbus.EventChainNode, map[string]any{"chain": slug, "node_id": "n1", "node_type": "agent", "status": "succeeded"})
	mk(eventbus.EventChainNode, map[string]any{"chain": slug, "node_id": "n2", "node_type": "approval", "status": "waiting"})
	if err := db.Create(&model.ChainNodeResult{SessionID: "s1", NodeID: "n1", ChainSlug: slug,
		Ref: "specialists/io-analysis", Report: `{"agent_name":"n1"}`, Status: "succeeded"}).Error; err != nil {
		t.Fatal(err)
	}
	return sessions, approvals, db, aid, sess
}

func TestReworkApprovalSchedulesResume(t *testing.T) {
	sessions, approvals, db, aid, sess := reworkFixture(t)
	ctx := context.Background()

	ok, err := sessions.ReworkApproval(ctx, aid, "n2", "上游数据不对，重做闸门", "admin")
	if err != nil || !ok {
		t.Fatalf("退回重跑应排程成功, ok=%v err=%v", ok, err)
	}
	a, err := repo.GetApproval(ctx, db, aid)
	if err != nil {
		t.Fatal(err)
	}
	if a.Status != model.ApprovalRejected {
		t.Fatalf("当前闸门应已驳回，实得 %s", a.Status)
	}
	// 队列里是合并后的新输入（原文 + 目标节点 + 说明）。
	inputs, err := repo.ListAdmittedInputs(ctx, db, sess.SessionID)
	if err != nil || len(inputs) != 1 {
		t.Fatalf("应恰有 1 条排队新输入, got=%d err=%v", len(inputs), err)
	}
	want := reworkInput("原始输入", "n2", "上游数据不对，重做闸门")
	if inputs[0].Content != want {
		t.Fatalf("新输入不符:\n got=%q\nwant=%q", inputs[0].Content, want)
	}
	if !strings.Contains(inputs[0].Content, "n2") {
		t.Fatalf("新输入应写明目标节点: %q", inputs[0].Content)
	}
	// 续跑锚点：InputSHA=新输入哈希；复用集含 n1。
	row, err := repo.GetChainResume(ctx, db, sess.SessionID)
	if err != nil || row == nil {
		t.Fatalf("续跑锚点应已落库, row=%v err=%v", row, err)
	}
	if row.InputSHA != encoding.Sha256(want) {
		t.Fatalf("锚点输入哈希应匹配新输入, got=%s", row.InputSHA)
	}
	if !row.Pinned {
		t.Fatal("退回重跑锚点必须带 Pinned（旧轮收尾不得删）")
	}
	nodes := repo.ChainResumeNodes(row)
	if len(nodes) != 1 || nodes[0].Path != "n1" {
		t.Fatalf("锚点复用集应含 n1, got=%+v", nodes)
	}
	// 审批单本身仍是已驳回（不是 pending）。
	if a.ApprovalID != aid {
		t.Fatalf("审批单标识不符: %s", a.ApprovalID)
	}
	_ = approvals
}

func TestReworkApprovalRejectsNonChainGate(t *testing.T) {
	sessions, approvals, db, aid, _ := reworkFixture(t)
	ctx := context.Background()
	// 把单据改成 plan 类型：只允许 chain_gate 退回。
	if err := db.Model(&model.Approval{}).Where("approval_id = ?", aid).
		Update("request_type", model.RequestTypePlan).Error; err != nil {
		t.Fatal(err)
	}
	// 直接走 session 服务（同一装配实例；approvals.Rework 会回调它）。
	if _, err := sessions.ReworkApproval(ctx, aid, "n2", "x", "admin"); err == nil ||
		!strings.Contains(err.Error(), "chain_gate") {
		t.Fatalf("非 chain_gate 应拒绝，实得 %v", err)
	}
	_ = approvals
}
