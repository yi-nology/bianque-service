package repo

// 评测域（EvalSet / EvalRun / EvalCaseResult）的行为判定（覆盖率补齐批次）：
//
// 钉的是**哨兵口径与列表序**：
//  1. GetEvalSet 无行 ⇒ 域内哨兵 ErrEvalSetNotFound（不是裸 gorm 错）；
//     GetEvalRun 无行 ⇒ ErrEvalRunNotFound；
//  2. ListEvalSets / ListEvalRuns 均按 id **倒序**（新在前）；ListEvalRuns 走 limit；
//  3. UpdateEvalRun 回写 status/done/route_hits/note 四列；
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

// 判据 3：UpdateEvalRun 回写四列（进度/终态）。
func TestUpdateEvalRunWritesProgressColumns(t *testing.T) {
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
	run.Status = "succeeded"
	run.Done = 3
	run.RouteHits = 2
	run.Note = "路由命中率 66%"
	if err := UpdateEvalRun(ctx, db, run); err != nil {
		t.Fatal(err)
	}
	got, err := GetEvalRun(ctx, db, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "succeeded" || got.Done != 3 || got.RouteHits != 2 {
		t.Fatalf("进度列应回写: %+v", got)
	}
	if got.Note != "路由命中率 66%" {
		t.Fatalf("备注应回写: %q", got.Note)
	}
}
