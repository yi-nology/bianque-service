package repo

// 评测域（EvalSet / EvalRun / EvalCaseResult）的行为判定（覆盖率补齐批次）：
//
// 钉的是**哨兵口径与列表序**：
//  1. GetEvalSet 无行 ⇒ 域内哨兵 ErrEvalSetNotFound（不是裸 gorm 错）；
//     GetEvalRun 无行 ⇒ ErrEvalRunNotFound；
//  2. ListEvalSets / ListEvalRuns 均按 id **倒序**（新在前）；ListEvalRuns 走 limit；
//  3. 运行行的写入面按意图拆开：UpdateEvalRunProgress 只回写进度列（**不碰
//     status**）；TransitionEvalRunStatus 是条件推进（仅 running → 终态，先到者胜）；
//  4. ListEvalCaseResults 按 run 过滤、按 id 升序。

import (
	"errors"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// 判据 1：域内哨兵（errors.Is 可判）。
func TestEvalDomainNotFoundSentinels(t *testing.T) {
	db, ctx := repoFixture(t)
	if _, err := GetEvalSet(ctx, db, 999); !errors.Is(err, ErrEvalSetNotFound) {
		t.Fatalf("无案例集应返 ErrEvalSetNotFound: %v", err)
	}
	if _, err := GetEvalRun(ctx, db, 999); !errors.Is(err, ErrEvalRunNotFound) {
		t.Fatalf("无运行应返 ErrEvalRunNotFound: %v", err)
	}
}

// 判据 2：列表倒序 + limit；案例集/运行/用例结果的关联。
func TestEvalDomainListOrderingAndLinkage(t *testing.T) {
	db, ctx := repoFixture(t)
	for _, name := range []string{"set-a", "set-b"} {
		if err := CreateEvalSet(ctx, db, &model.EvalSet{Name: name, CasesJSON: "[]", CaseCount: 0}); err != nil {
			t.Fatal(err)
		}
	}
	sets, err := ListEvalSets(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(sets) != 2 || sets[0].Name != "set-b" {
		t.Fatalf("案例集应按 id 倒序: %+v", sets)
	}
	set, err := GetEvalSet(ctx, db, sets[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	if set.Name != "set-a" {
		t.Fatalf("案例集应如实返回: %+v", set)
	}

	// 运行行
	for i := 0; i < 3; i++ {
		if err := CreateEvalRun(ctx, db, &model.EvalRun{SetID: set.ID, SetName: set.Name, Status: "running", Total: 3}); err != nil {
			t.Fatal(err)
		}
	}
	runs, err := ListEvalRuns(ctx, db, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 {
		t.Fatalf("limit 应生效: %d", len(runs))
	}
	if runs[0].ID <= runs[1].ID {
		t.Fatalf("运行应按 id 倒序: %+v", runs)
	}
	run, err := GetEvalRun(ctx, db, runs[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.SetName != "set-a" {
		t.Fatalf("运行应如实返回: %+v", run)
	}

	// 用例结果按 run 过滤
	if err := CreateEvalCaseResult(ctx, db, &model.EvalCaseResult{RunID: run.ID, CaseID: "c1", Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	if err := CreateEvalCaseResult(ctx, db, &model.EvalCaseResult{RunID: run.ID, CaseID: "c2", Status: "failed"}); err != nil {
		t.Fatal(err)
	}
	if err := CreateEvalCaseResult(ctx, db, &model.EvalCaseResult{RunID: runs[1].ID, CaseID: "other", Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	results, err := ListEvalCaseResults(ctx, db, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("应只返该 run 的用例结果: %d", len(results))
	}
	if results[0].CaseID != "c1" || results[1].CaseID != "c2" {
		t.Fatalf("用例结果应按 id 升序: %+v", results)
	}
}

// 判据 3a：进度回写**不得碰 status**（批次五百五十六 B 审查实弹修竞态）。
//
// 旧写法是整行回写（含 status），而进度回写用的是**循环开头**读的旧行快照
// ⇒ 管理面刚落的 cancelled 被旧快照的 running 覆盖 ⇒「点了停止仍继续跑下一条」。
func TestUpdateEvalRunProgressDoesNotTouchStatus(t *testing.T) {
	db, ctx := repoFixture(t)
	if err := CreateEvalSet(ctx, db, &model.EvalSet{Name: "set-a", CasesJSON: "[]"}); err != nil {
		t.Fatal(err)
	}
	set, err := GetEvalSet(ctx, db, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateEvalRun(ctx, db, &model.EvalRun{SetID: set.ID, SetName: set.Name, Status: "running", Total: 3}); err != nil {
		t.Fatal(err)
	}
	run, err := GetEvalRun(ctx, db, 1)
	if err != nil {
		t.Fatal(err)
	}
	// 管理面取消落终态
	if ok, err := TransitionEvalRunStatus(ctx, db, run.ID, "cancelled"); err != nil || !ok {
		t.Fatalf("running → cancelled 应命中: ok=%v err=%v", ok, err)
	}
	// runner 侧回写进度：手里是**循环开头的旧快照**（status 仍是 running）
	run.Done = 3
	run.RouteHits = 2
	run.Status = "running"
	if err := UpdateEvalRunProgress(ctx, db, run); err != nil {
		t.Fatal(err)
	}
	got, err := GetEvalRun(ctx, db, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "cancelled" {
		t.Fatalf("进度回写不得覆盖 status（cancelled 被旧快照写回 %q）: %+v", got.Status, got)
	}
	if got.Done != 3 || got.RouteHits != 2 {
		t.Fatalf("进度列应回写: %+v", got)
	}
}

// 判据 3b：状态推进是**条件推进**（WHERE status='running'）——终态不可被后写者
// 覆盖，先到者胜。
func TestTransitionEvalRunStatusOnlyFromRunning(t *testing.T) {
	db, ctx := repoFixture(t)
	if err := CreateEvalSet(ctx, db, &model.EvalSet{Name: "set-a", CasesJSON: "[]"}); err != nil {
		t.Fatal(err)
	}
	set, err := GetEvalSet(ctx, db, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateEvalRun(ctx, db, &model.EvalRun{SetID: set.ID, SetName: set.Name, Status: "running", Total: 1}); err != nil {
		t.Fatal(err)
	}
	run, err := GetEvalRun(ctx, db, 1)
	if err != nil {
		t.Fatal(err)
	}
	ok, err := TransitionEvalRunStatus(ctx, db, run.ID, "cancelled")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("running → cancelled 应命中")
	}
	// 已终态：再推进不命中，状态保持不变
	ok, err = TransitionEvalRunStatus(ctx, db, run.ID, "succeeded")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("终态再推进应不命中（终态不可被后写者覆盖）")
	}
	got, err := GetEvalRun(ctx, db, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "cancelled" {
		t.Fatalf("终态应保持 cancelled: %+v", got)
	}
}
