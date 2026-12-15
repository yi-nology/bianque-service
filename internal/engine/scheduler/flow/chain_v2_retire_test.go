package flow

// v2 树模型退役判据（spec 2026-10-22 §5.9）。
//
// 退役的形态：**响亮失败**，不是静默失效。
//
// 为什么这条必须有判据：删掉 v2 执行路径后，存量 v2 模板若还在库里，
// 最坏的形态是「解析得到、装载进视图、点运行没反应」——用户完全无从判断
// 是模板坏了还是平台坏了。故引擎必须**明确报错 + 给出修法**。

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// TestRunPackChainRejectsV2Chain v2 链 ⇒ 明确报错（含修法），不是静默。
func TestRunPackChainRejectsV2Chain(t *testing.T) {
	s, db, _ := chainResumeFixture(t)
	ctx := context.Background()
	_ = repo.CreateSession(ctx, db, &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionCreated})
	// v2 树链（退役前的老形态）。
	v2 := &agents.ChainDef{Slug: chainResumeSlug, Steps: []agents.ChainStep{
		{Agent: "specialists/memory-analysis", Instruction: "内存分析 {{input}}"},
	}}
	sess := &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionRunning}
	_, err := s.RunPackChain(ctx, sess, "输入", "输入", v2, false)
	if err == nil {
		t.Fatalf("v2 树链应被明确拒绝（退役）")
	}
	if !strings.Contains(err.Error(), "退役") {
		t.Fatalf("错误应点名「退役」: %v", err)
	}
	if !strings.Contains(err.Error(), "migrate") {
		t.Fatalf("错误应给出修法（迁移命令）: %v", err)
	}
}

// TestRunPackChainGraphStillRuns 图链仍正常跑（退役没有伤到新路径）。
func TestRunPackChainGraphStillRuns(t *testing.T) {
	s, db, calls := chainResumeFixture(t)
	ctx := context.Background()
	_ = repo.CreateSession(ctx, db, &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionCreated})
	sess := &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionRunning}
	ch := s.c.Deps().Chains[chainResumeSlug]
	if !ch.IsGraph() {
		t.Fatalf("夹具链应是图模型")
	}
	rep, err := s.RunPackChain(ctx, sess, "输入", "输入", ch, false)
	if err != nil || rep == nil {
		t.Fatalf("图链应正常跑: %v", err)
	}
	if calls.Load() == 0 {
		t.Fatalf("图链应烧了 LLM")
	}
}

// TestChainEmptyConclusion 无报告产出链终报结论兜底（43 实弹 e2e 审批链空壳）。
func TestChainEmptyConclusion(t *testing.T) {
	if got := chainEmptyConclusion("workflow/custom/e2e-approval-gate", 3, ""); !strings.Contains(got, "执行完成") || !strings.Contains(got, "3 个节点") {
		t.Fatalf("空报告兜底文案不符: %q", got)
	}
	if got := chainEmptyConclusion("workflow/x", 2, "人工闸门驳回，链终止"); !strings.Contains(got, "已终止") || !strings.Contains(got, "人工闸门驳回") {
		t.Fatalf("终止语义未保留: %q", got)
	}
}
