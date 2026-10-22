package overview

// 模型维「均耗时」的分母口径：**有效耗时样本数**，不是总调用数。
//
// 缺陷形态（2026-10-22 实测）：累加时已跳过 `duration_ms=0` 的样本——那不是
// 「零耗时」，是「**没采到耗时**」（上游流式路径缺起点，见台账 §8.51.7）——
// 但求均值时却除以**总调用数** ⇒ 每一次「没采到耗时」的调用都把均值往下摊
// ⇒ 均值被**系统性低估**。
//
// 为什么现在就修（不等上游修好再说）：上游修好后，统计窗口里会**同时**存在
// 修前（duration_ms=0）与修后（真值）的调用——正是本判据覆盖的**混合样本**形态。
// 不修的话，那段过渡期的「均耗时」列会持续偏低，而且**看不出偏低**（数字看着正常）。
//
// 对照面：分位面（`latencyStats`）早就是诚实口径（跳 0 样本 + 暴露样本数）
// ⇒ 两个面对同一份数据给出两个口径，是「同一个数两个说法」的典型形态。

import (
	"context"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestUsageReportModelAvgUsesValidDurationSamples(t *testing.T) {
	ov, _, db := newOverviewFixture(t)
	ctx := context.Background()
	now := time.Now()

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.Create(&model.Session{SessionID: "avg-a1", CaseID: "c1", Status: model.SessionSucceeded,
		Creator: "u1", CreatedAt: now, UpdatedAt: now}).Error)

	// 同一模型：2 次采到耗时（5000/7000）+ 3 次没采到耗时（0）。
	for _, ms := range []int64{5000, 7000, 0, 0, 0} {
		must(db.Create(&model.Event{SessionID: "avg-a1", Type: "llm_usage", Level: "info",
			Payload: []byte(`{"model":"m-avg","prompt_tokens":1,"completion_tokens":1,"duration_ms":` +
				fmtInt(ms) + `}`), CreatedAt: now}).Error)
	}

	rep, err := ov.UsageReport(ctx, 7, "")
	if err != nil {
		t.Fatal(err)
	}
	var row *UsageModelRow
	for i := range rep.ByModel {
		if rep.ByModel[i].Model == "m-avg" {
			row = &rep.ByModel[i]
			break
		}
	}
	if row == nil {
		t.Fatalf("模型段缺 m-avg 行: %+v", rep.ByModel)
	}
	// 调用数**含**没采到耗时的调用（它是真实发生的调用，只是不带耗时）。
	if row.Calls != 5 {
		t.Fatalf("调用数应含未采到耗时的调用: %+v", row)
	}
	// 均值 = (5000+7000)/2 = 6000（除以有效样本数 2；若除以总调用数 5 则得 2400 ⇒ 低估 2.5 倍）。
	if row.AvgMS != 6000 {
		t.Fatalf("均耗时应按有效耗时样本数求均值 = 6000（除以总调用数会低估）: %+v", row)
	}
}
