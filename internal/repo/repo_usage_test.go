package repo

// 总览聚合投影的行为判定（覆盖率补齐批次）：
//
// 钉的是**聚合口径**，不是「查得到数」：
//  1. 窗口是半开区间 [since, until)：created_at == until 的会话**不计入**；
//     created_at == since 的会话**计入**（边界两端各钉一条）；
//  2. creator 非空 ⇒ 只统计该属主会话（普通用户态总览）；空 ⇒ 全量（admin）；
//  3. COALESCE 兜空表 ⇒ 空窗口返回零值而非 NULL 扫描零值；
//  4. CountStepAgents 按 agent_slug 分组、按次数降序、limit 截断；creator 过滤
//     经会话属主子查询（bq_case_step 自身无属主列）；
//  5. ListSessionsSince 的 cap 截断（超大规模降级趋势精度，不阻塞页面）；
//  6. 跟进率：分母=窗口内 succeeded 会话数，分子=终报 JSON 携带 needs_followup 键者。

import (
	"testing"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// seedUsageSession 落一个带用量与创建时间的会话。
func seedUsageSession(t *testing.T, db *gorm.DB, id, creator, status string, createdAt time.Time, prompt, completion, calls int64, cost float64, reportJSON string) {
	t.Helper()
	s := &model.Session{
		SessionID:        id,
		CaseID:           "case-" + id,
		Creator:          creator,
		Entry:            "incident",
		Status:           status,
		PromptTokens:     prompt,
		CompletionTokens: completion,
		LLMCalls:         calls,
		CostUSD:          cost,
		FinalReportJSON:  reportJSON,
		CreatedAt:        createdAt,
		UpdatedAt:        createdAt,
	}
	if err := db.Create(s).Error; err != nil {
		t.Fatalf("落会话 %s 失败: %v", id, err)
	}
}

// 判据 1：半开窗口 [since, until) 的两端边界。
func TestSumSessionUsageBetweenHalfOpenWindow(t *testing.T) {
	db, ctx := repoFixture(t)
	base := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	since := base
	until := base.Add(time.Hour)
	seedUsageSession(t, db, "s-in", "alice", model.SessionSucceeded, since, 10, 5, 2, 1.5, "")
	seedUsageSession(t, db, "s-mid", "alice", model.SessionSucceeded, since.Add(30*time.Minute), 20, 10, 4, 2.5, "")
	seedUsageSession(t, db, "s-until", "alice", model.SessionSucceeded, until, 999, 999, 99, 99, "")
	seedUsageSession(t, db, "s-before", "alice", model.SessionSucceeded, since.Add(-time.Nanosecond), 777, 777, 77, 77, "")

	agg, err := SumSessionUsageBetween(ctx, db, since, until, "")
	if err != nil {
		t.Fatal(err)
	}
	if agg.Sessions != 2 {
		t.Fatalf("半开窗口应只含 since<=t<until 两条: %d", agg.Sessions)
	}
	if agg.PromptTokens != 30 || agg.CompletionTokens != 15 {
		t.Fatalf("token 合计应只含窗口内两条: p=%d c=%d", agg.PromptTokens, agg.CompletionTokens)
	}
	if agg.LLMCalls != 6 {
		t.Fatalf("llm_calls 合计应只含窗口内两条: %d", agg.LLMCalls)
	}
	if agg.CostUSD != 4.0 {
		t.Fatalf("cost 合计应只含窗口内两条: %v", agg.CostUSD)
	}
}

// 判据 2：creator 过滤 —— 普通用户态只看自己的会话。
func TestUsageAggregatesRespectCreatorScope(t *testing.T) {
	db, ctx := repoFixture(t)
	now := time.Now()
	seedUsageSession(t, db, "s-alice", "alice", model.SessionSucceeded, now, 10, 5, 1, 1, "")
	seedUsageSession(t, db, "s-bob", "bob", model.SessionFailed, now, 100, 50, 10, 10, "")

	counts, err := CountSessionsByStatus(ctx, db, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(counts) != 2 {
		t.Fatalf("全量应有两个状态桶: %+v", counts)
	}
	mine, err := CountSessionsByStatus(ctx, db, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(mine) != 1 || mine[0].Status != model.SessionSucceeded || mine[0].N != 1 {
		t.Fatalf("creator 过滤应只留本人状态桶: %+v", mine)
	}
	agg, err := SumSessionUsageBetween(ctx, db, now.Add(-time.Hour), now.Add(time.Hour), "alice")
	if err != nil {
		t.Fatal(err)
	}
	if agg.Sessions != 1 || agg.PromptTokens != 10 {
		t.Fatalf("creator 过滤应只算本人用量: %+v", agg)
	}
	win, err := CountSessionsByStatusBetween(ctx, db, now.Add(-time.Hour), now.Add(time.Hour), "alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(win) != 1 || win[0].N != 1 {
		t.Fatalf("窗口版 creator 过滤应只留本人: %+v", win)
	}
}

// 判据 3：空窗口 ⇒ 零值聚合（COALESCE 兜空表 SUM=NULL 的坑）。
func TestSumSessionUsageBetweenEmptyWindowZero(t *testing.T) {
	db, ctx := repoFixture(t)
	now := time.Now()
	seedUsageSession(t, db, "s1", "alice", model.SessionSucceeded, now, 10, 5, 1, 1, "")
	agg, err := SumSessionUsageBetween(ctx, db, now.Add(time.Hour), now.Add(2*time.Hour), "")
	if err != nil {
		t.Fatal(err)
	}
	if agg.Sessions != 0 || agg.PromptTokens != 0 || agg.CompletionTokens != 0 || agg.LLMCalls != 0 || agg.CostUSD != 0 {
		t.Fatalf("空窗口应回落零值: %+v", agg)
	}
}

// 判据 4：专家执行分布——分组、降序、limit 截断、creator 子查询过滤。
func TestCountStepAgentsGroupOrderLimitAndCreator(t *testing.T) {
	db, ctx := repoFixture(t)
	now := time.Now()
	seedUsageSession(t, db, "s-alice", "alice", model.SessionSucceeded, now, 0, 0, 0, 0, "")
	seedUsageSession(t, db, "s-bob", "bob", model.SessionSucceeded, now, 0, 0, 0, 0, "")
	mkStep := func(sessionID, agent, status string) {
		if err := db.Create(&model.CaseStep{SessionID: sessionID, CaseID: "c", AgentSlug: agent, Status: status}).Error; err != nil {
			t.Fatal(err)
		}
	}
	mkStep("s-alice", "k8sgpt", "succeeded")
	mkStep("s-alice", "k8sgpt", "succeeded")
	mkStep("s-alice", "k8sgpt", "failed")
	mkStep("s-alice", "argus", "succeeded")
	mkStep("s-bob", "other", "succeeded")

	all, err := CountStepAgents(ctx, db, now.Add(-time.Hour), 10, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("全量应有三个专家: %+v", all)
	}
	if all[0].Agent != "k8sgpt" || all[0].N != 3 {
		t.Fatalf("应按次数降序: %+v", all)
	}
	// limit 截断
	top, err := CountStepAgents(ctx, db, now.Add(-time.Hour), 1, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(top) != 1 || top[0].Agent != "k8sgpt" {
		t.Fatalf("limit 应截断: %+v", top)
	}
	// creator 过滤（bq_case_step 无属主列 ⇒ 经会话属主子查询）
	mine, err := CountStepAgents(ctx, db, now.Add(-time.Hour), 10, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(mine) != 2 {
		t.Fatalf("creator 过滤后应只剩本人会话的专家: %+v", mine)
	}
	for _, a := range mine {
		if a.Agent == "other" {
			t.Fatalf("creator 过滤越界: %+v", mine)
		}
	}
}

// 判据 5：ListSessionsSince 的 cap 截断与 creator 过滤。
func TestListSessionsSinceCapsAndFilters(t *testing.T) {
	db, ctx := repoFixture(t)
	now := time.Now()
	seedUsageSession(t, db, "s1", "alice", model.SessionSucceeded, now.Add(-3*time.Hour), 1, 1, 1, 1, "")
	seedUsageSession(t, db, "s2", "alice", model.SessionSucceeded, now.Add(-2*time.Hour), 2, 2, 1, 1, "")
	seedUsageSession(t, db, "s3", "bob", model.SessionSucceeded, now.Add(-time.Hour), 3, 3, 1, 1, "")

	rows, err := ListSessionsSince(ctx, db, now.Add(-4*time.Hour), 10, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("应返 3 行: %d", len(rows))
	}
	if rows[0].PromptTokens != 1 || rows[2].PromptTokens != 3 {
		t.Fatalf("应按 id 升序（老→新）: %+v", rows)
	}
	capped, err := ListSessionsSince(ctx, db, now.Add(-4*time.Hour), 2, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(capped) != 2 {
		t.Fatalf("cap 应截断: %d", len(capped))
	}
	mine, err := ListSessionsSince(ctx, db, now.Add(-4*time.Hour), 10, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(mine) != 2 {
		t.Fatalf("creator 过滤应只返本人会话: %d", len(mine))
	}
}

// 判据 6：跟进率——分母=窗口内 succeeded 会话，分子=终报带 needs_followup 键者。
func TestCountSessionsFollowupBetween(t *testing.T) {
	db, ctx := repoFixture(t)
	now := time.Now()
	seedUsageSession(t, db, "s-fu", "alice", model.SessionSucceeded, now, 0, 0, 0, 0, `{"needs_followup":true}`)
	seedUsageSession(t, db, "s-nofu", "alice", model.SessionSucceeded, now, 0, 0, 0, 0, `{"ok":1}`)
	seedUsageSession(t, db, "s-failed", "alice", model.SessionFailed, now, 0, 0, 0, 0, `{"needs_followup":true}`)

	total, with, err := CountSessionsFollowupBetween(ctx, db, now.Add(-time.Hour), now.Add(time.Hour), "")
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 {
		t.Fatalf("分母应只算 succeeded 会话: %d", total)
	}
	if with != 1 {
		t.Fatalf("分子应只算终报带 needs_followup 键的: %d", with)
	}
	// creator 过滤同口径
	total, with, err = CountSessionsFollowupBetween(ctx, db, now.Add(-time.Hour), now.Add(time.Hour), "bob")
	if err != nil {
		t.Fatal(err)
	}
	if total != 0 || with != 0 {
		t.Fatalf("他人会话不得计入: total=%d with=%d", total, with)
	}
}
