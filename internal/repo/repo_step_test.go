package repo

// 环节（CaseStep）聚合的行为判定（覆盖率补齐批次）：
//
// 钉的是**状态机守卫与条件 UPDATE 的后果**：
//  1. TransitionStep 的转移表硬守卫：非法转移（如 created→succeeded）直接报错
//     且**不落库**（守卫此前只存在于注释层，非法转移会照常落库）；
//  2. 条件 UPDATE 的 CAS 语义：from 不匹配 ⇒ 零行（返回 false）；
//  3. from 空 = 不校验前置态（恢复/纠偏路径专用），且不加 status 条件；
//  4. 时间戳补位：迁 running 补 started_at；迁终态补 finished_at；
//  5. SetStepError 仅允许从 created/running 置 failed（已终态者零行）；
//  6. NextSessionSeq 跨轮累加取号（不回退）；
//  7. GetStep 无行 ⇒ 404 业务错误；ListStepsBySession 按 (seq, id) 升序。

import (
	"encoding/json"
	"testing"

	"github.com/yi-nology/goagent-kernel/statemachine"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func seedStep(t *testing.T, db *gorm.DB, sessionID, agent, status string, seq int) *model.CaseStep {
	t.Helper()
	s := &model.CaseStep{
		SessionID: sessionID,
		CaseID:    "case-" + sessionID,
		AgentSlug: agent,
		Status:    status,
		Seq:       seq,
	}
	if err := CreateStep(t.Context(), db, s); err != nil {
		t.Fatalf("落环节失败: %v", err)
	}
	return s
}

// 判据 1：非法转移 ⇒ 报错且不落库。
func TestTransitionStepRejectsIllegalTransition(t *testing.T) {
	db, ctx := repoFixture(t)
	st := seedStep(t, db, "s1", "k8sgpt", statemachine.StatusCreated, 1)

	ok, err := TransitionStep(ctx, db, st.ID, statemachine.StatusCreated, statemachine.StatusSucceeded)
	if err == nil {
		t.Fatal("created→succeeded 是非法转移，应报错")
	}
	if ok {
		t.Fatal("非法转移不得返回命中")
	}
	got, err := GetStep(ctx, db, st.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != statemachine.StatusCreated {
		t.Fatalf("非法转移不得落库: %s", got.Status)
	}
}

// 判据 2：合法转移命中并补时间戳；CAS 前置态不匹配 ⇒ 零行。
func TestTransitionStepValidTransitionAndCas(t *testing.T) {
	db, ctx := repoFixture(t)
	st := seedStep(t, db, "s1", "k8sgpt", statemachine.StatusCreated, 1)

	ok, err := TransitionStep(ctx, db, st.ID, statemachine.StatusCreated, statemachine.StatusRunning)
	if err != nil || !ok {
		t.Fatalf("created→running 应命中: ok=%v err=%v", ok, err)
	}
	got, err := GetStep(ctx, db, st.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != statemachine.StatusRunning {
		t.Fatalf("状态应迁至 running: %s", got.Status)
	}
	if got.StartedAt == nil {
		t.Fatal("迁 running 应补 started_at")
	}

	// 前置态不匹配 ⇒ 零行（他方已迁移）。
	// 用**合法**转移 created→skipped：守卫放行，但库中状态已是 running ⇒ 条件 UPDATE 零行。
	ok, err = TransitionStep(ctx, db, st.ID, statemachine.StatusCreated, statemachine.StatusSkipped)
	if err != nil || ok {
		t.Fatalf("前置态不匹配应零行: ok=%v err=%v", ok, err)
	}
	got, err = GetStep(ctx, db, st.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != statemachine.StatusRunning {
		t.Fatalf("零行迁移不得改状态: %s", got.Status)
	}
	// 合法续迁 running→succeeded 补 finished_at
	ok, err = TransitionStep(ctx, db, st.ID, statemachine.StatusRunning, statemachine.StatusSucceeded)
	if err != nil || !ok {
		t.Fatalf("running→succeeded 应命中: ok=%v err=%v", ok, err)
	}
	got, err = GetStep(ctx, db, st.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.FinishedAt == nil {
		t.Fatal("迁终态应补 finished_at")
	}
}

// 判据 3：from 空 = 不校验转移表、不加状态条件（恢复/纠偏路径）。
func TestTransitionStepEmptyFromSkipsGuard(t *testing.T) {
	db, ctx := repoFixture(t)
	st := seedStep(t, db, "s1", "k8sgpt", statemachine.StatusSucceeded, 1)

	// created→succeeded 非法，但 from 空时跳过守卫
	ok, err := TransitionStep(ctx, db, st.ID, "", statemachine.StatusFailed)
	if err != nil || !ok {
		t.Fatalf("from 空应跳过守卫并命中: ok=%v err=%v", ok, err)
	}
	got, err := GetStep(ctx, db, st.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != statemachine.StatusFailed {
		t.Fatalf("状态应被改写: %s", got.Status)
	}
}

// 判据 4：SetStepError 仅允许从 created/running 置 failed。
func TestSetStepErrorOnlyFromLiveStates(t *testing.T) {
	db, ctx := repoFixture(t)
	live := seedStep(t, db, "s1", "a", statemachine.StatusRunning, 1)
	done := seedStep(t, db, "s1", "b", statemachine.StatusSucceeded, 2)

	ok, err := SetStepError(ctx, db, live.ID, "连接超时")
	if err != nil || !ok {
		t.Fatalf("running 环节应可置失败: ok=%v err=%v", ok, err)
	}
	got, err := GetStep(ctx, db, live.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != statemachine.StatusFailed || got.Error != "连接超时" {
		t.Fatalf("失败原因应落库: status=%s err=%q", got.Status, got.Error)
	}
	if got.FinishedAt == nil {
		t.Fatal("置失败应补 finished_at")
	}
	// 已终态者零行
	ok, err = SetStepError(ctx, db, done.ID, "迟到错误")
	if err != nil || ok {
		t.Fatalf("已终态环节不得被置失败: ok=%v err=%v", ok, err)
	}
	got2, err := GetStep(ctx, db, done.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got2.Status != statemachine.StatusSucceeded || got2.Error != "" {
		t.Fatalf("终态环节不得被改写: status=%s err=%q", got2.Status, got2.Error)
	}
}

// 判据 5：NextSessionSeq 跨轮累加取号。
func TestNextSessionSeqAccumulates(t *testing.T) {
	db, ctx := repoFixture(t)
	seq, err := NextSessionSeq(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if seq != 1 {
		t.Fatalf("空会话应取号 1: %d", seq)
	}
	seedStep(t, db, "s1", "a", statemachine.StatusSucceeded, 1)
	seedStep(t, db, "s1", "b", statemachine.StatusSucceeded, 4)
	seq, err = NextSessionSeq(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if seq != 5 {
		t.Fatalf("应取 max(seq)+1=5: %d", seq)
	}
	// 另一会话独立取号
	seq, err = NextSessionSeq(ctx, db, "s2")
	if err != nil {
		t.Fatal(err)
	}
	if seq != 1 {
		t.Fatalf("会话间取号应独立: %d", seq)
	}
}

// 判据 6：GetStep 无行 ⇒ 404 业务错误；ListStepsBySession 按 (seq, id) 升序。
func TestGetStepNotFoundAndListOrdering(t *testing.T) {
	db, ctx := repoFixture(t)
	if _, err := GetStep(ctx, db, 999); err == nil {
		t.Fatal("不存在的环节应报错")
	}
	seedStep(t, db, "s1", "a", statemachine.StatusSucceeded, 2)
	seedStep(t, db, "s1", "b", statemachine.StatusSucceeded, 1)
	seedStep(t, db, "s1", "c", statemachine.StatusSucceeded, 1)

	steps, err := ListStepsBySession(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 3 {
		t.Fatalf("应返 3 条: %d", len(steps))
	}
	if steps[0].Seq != 1 || steps[0].AgentSlug != "b" {
		t.Fatalf("应按 (seq, id) 升序: %+v", steps)
	}
}

// 判据 7：报告落库与专家能力画像（成功率 = succeeded 占比）。
func TestSetStepReportAndExpertCapability(t *testing.T) {
	db, ctx := repoFixture(t)
	st := seedStep(t, db, "s1", "k8sgpt", statemachine.StatusSucceeded, 1)
	seedStep(t, db, "s1", "k8sgpt", statemachine.StatusFailed, 2)
	seedStep(t, db, "s1", "argus", statemachine.StatusSucceeded, 3)

	raw := json.RawMessage(`{"ok":true}`)
	if err := SetStepReport(ctx, db, st.ID, raw); err != nil {
		t.Fatal(err)
	}
	got, err := GetStep(ctx, db, st.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(got.ReportJSON) != string(raw) {
		t.Fatalf("报告应落库: %s", got.ReportJSON)
	}

	caps, err := ListExpertCapabilities(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(caps) != 2 {
		t.Fatalf("应有两个专家画像: %+v", caps)
	}
	for _, c := range caps {
		switch c.Slug {
		case "k8sgpt":
			if c.Runs != 2 || c.SuccessRate != 0.5 {
				t.Fatalf("k8sgpt 画像应 runs=2 成功率=0.5: %+v", c)
			}
		case "argus":
			if c.Runs != 1 || c.SuccessRate != 1 {
				t.Fatalf("argus 画像应 runs=1 成功率=1: %+v", c)
			}
		default:
			t.Fatalf("出现未知专家: %+v", c)
		}
	}
}
