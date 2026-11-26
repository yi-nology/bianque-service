package scheduler

// 终态收尾的 CAS 守门员测试。
//
// # 为什么钉「守门员」而不是钉「症状」
//
// 已知风险（扁鹊 AGENTS.md §编排内核外仓 → commitgate 条目）：
// `flow.FinalizeStepReport` 丢弃了 `TransitionStep` 的返回值（`_, _ =`），
// 独占失败（条件迁移 0 行）时**仍照发** `step_finished` / `validated` 事件
// ⇒ 终态事件可能重复（审计面不一致）。
//
// 该风险的**可达性**已实查排除：generalist 三处收尾各自 `return`（互斥分支），
// 且 `evalID` 每次调用由 `OpenFlowStep` **新开** step 行 ⇒ 同一 stepID 至多收尾一次。
//
// 但「不可达」是**调用点的性质**，钉不住；能被机械钉住的是**代码里真实存在的那道闸**：
// `repo.TransitionStep` 的条件 UPDATE（`WHERE id = ? AND status = ?`）——
// 二次收尾时迁移不生效，行终态不被改写。风险恰在**这道闸被拆**时
// 才从「潜在」变成「已证实」。故本用例钉闸，不钉症状：
// 症状（事件重复）今天无法复现（不可达），闸（CAS）天天在跑。
//
// # 残留缺口（有意不改）
//
// 事件侧仍不与行状态严格一致：条件迁移失败时事件照发。改它（拿返回值决定发不发事件）
// 会把「事件与行矛盾」换成「行永久 running 且无事件」（DB 抖动场景），
// 两者都不是纯改善 ⇒ 处置纪律是「先确认可达性；确不会则钉住不变式」。
// 若将来该路径变为可达，修法是**一行级**的：拿返回值决定发不发事件。

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/goagent-kernel/protocol"
)

// TestFinalizeStepReportTwiceKeepsTerminalRow 同一 stepID 二次收尾：
// 行终态不被改写（守门员在位）。
func TestFinalizeStepReportTwiceKeepsTerminalRow(t *testing.T) {
	s := finalizeGuardFixture(t)
	db := s.d().DB
	ctx := context.Background()
	sess := &model.Session{SessionID: "sess-guard-cas-1", CaseID: "case-guard-cas-1",
		Entry: "incident", Host: "localhost", Status: "running"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		AgentSlug: "platform/generalist", StepType: "readonly", Depth: 1, Status: contract.StepRunning}
	if err := db.Create(step).Error; err != nil {
		t.Fatal(err)
	}

	s.flow().FinalizeStepReport(ctx, sess, step.ID, "platform/generalist",
		&protocol.Report{AgentName: "通用顾问Agent", Summary: "首轮收口"}, map[string]any{"confidence": "high"})
	// 二次收尾：假设收尾路径将来变成可重入（今天不可达——见文件头说明）
	s.flow().FinalizeStepReport(ctx, sess, step.ID, "platform/generalist",
		&protocol.Report{AgentName: "通用顾问Agent", Summary: "二次收口"}, map[string]any{"confidence": "low"})

	var got model.CaseStep
	if err := db.First(&got, step.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.Status != contract.StepSucceeded {
		t.Fatalf("二次收尾不得改写行终态: %s", got.Status)
	}
}

// TestTransitionStepIsCAS 终态迁移是**条件**更新：前置态不匹配的迁移 0 行
// （竞态失败），不得无条件改写行终态。
//
// 这条是上一条用例的守门员本体：上一条钉「二次收尾不改写行」，这条钉
// 「为什么不会改写」——条件 UPDATE 的 WHERE 前置态。
func TestTransitionStepIsCAS(t *testing.T) {
	s := finalizeGuardFixture(t)
	db := s.d().DB
	ctx := context.Background()
	sess := &model.Session{SessionID: "sess-guard-cas-2", CaseID: "case-guard-cas-2",
		Entry: "incident", Host: "localhost", Status: "running"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		AgentSlug: "platform/generalist", StepType: "readonly", Depth: 1, Status: contract.StepRunning}
	if err := db.Create(step).Error; err != nil {
		t.Fatal(err)
	}

	// 首次迁移 running→succeeded：成功
	ok, err := repo.TransitionStep(ctx, db, step.ID, contract.StepRunning, contract.StepSucceeded)
	if err != nil || !ok {
		t.Fatalf("首次迁移应成功: ok=%v err=%v", ok, err)
	}

	// 二次迁移 running→failed：前置态已不匹配 ⇒ 竞态失败（0 行），不是无条件改写
	ok, err = repo.TransitionStep(ctx, db, step.ID, contract.StepRunning, contract.StepFailed)
	if err == nil && ok {
		t.Fatal("CAS 守门员失效：已终态行被再次迁移（这正是「重复终态事件」从潜在变已证实的入口）")
	}

	var got model.CaseStep
	if err := db.First(&got, step.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.Status != contract.StepSucceeded {
		t.Fatalf("被拒的二次迁移不得改写行终态: %s", got.Status)
	}
}
