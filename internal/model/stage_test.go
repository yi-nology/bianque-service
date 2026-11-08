package model

import (
	"testing"
)

// TestStageCoversEverySessionStatus 穷尽性：SessionTransitions 的每个键（= 全部可写入的
// 会话状态）都必须算得出阶段。新增状态忘了在 StageOf 里归位，这里直接红。
func TestStageCoversEverySessionStatus(t *testing.T) {
	known := map[Stage]bool{}
	for _, s := range AllStages() {
		known[s] = true
	}
	statuses := map[string]bool{}
	for from := range SessionTransitions {
		statuses[from] = true
	}
	for _, to := range SessionTransitions {
		for _, s := range to {
			statuses[s] = true
		}
	}
	for _, s := range SessionTerminalStatuses {
		statuses[s] = true
	}
	for s := range statuses {
		got := StageOf(StageInput{Status: s})
		if got == "" {
			t.Fatalf("会话状态 %q 算不出阶段", s)
		}
		if !known[got] {
			t.Fatalf("会话状态 %q 落到未登记阶段 %q", s, got)
		}
	}
}

// TestEveryStageReachable 可达性：每个阶段常量都必须被至少一种输入产出。
// 只有穷尽性没有可达性时，一个写了永不产出的常量不会被发现——那是装饰常量。
func TestEveryStageReachable(t *testing.T) {
	cases := map[Stage]StageInput{
		StageNeedsInput:    {Status: SessionRunning, InputDeliveryFailed: true},
		StageNeedsAnswer:   {Status: SessionRunning, PendingQuestion: "用哪个集群？"},
		StageNeedsApproval: {Status: SessionWaitingApproval, PendingApproval: true},
		StageNeedsReview:   {Status: SessionSucceeded, NeedsReview: true},
		StageBlocked:       {Status: SessionRunning, ReportBlocked: true},
		StageQueued:        {Status: SessionCreated},
		StageRunning:       {Status: SessionRunning},
		StageDone:          {Status: SessionSucceeded},
	}
	for want, in := range cases {
		if got := StageOf(in); got != want {
			t.Fatalf("输入 %+v 期望阶段 %q，实得 %q", in, want, got)
		}
	}
	// 每个常量都必须出现在上面这张表里（新增阶段忘了给用例 ⇒ 红）。
	for _, s := range AllStages() {
		if _, ok := cases[s]; !ok {
			t.Fatalf("阶段 %q 没有可达性用例", s)
		}
	}
}

// TestStagePrecedence 优先级：顺序本身就是语义，逐条钉住。
func TestStagePrecedence(t *testing.T) {
	cases := []struct {
		name string
		in   StageInput
		want Stage
	}{
		// 存疑压过终态与一切「等人」条件。
		{"终态存疑→待评审", StageInput{Status: SessionSucceeded, NeedsReview: true, PendingApproval: true}, StageNeedsReview},
		{"报告就绪→待评审", StageInput{Status: SessionRunning, ReportReady: true, PendingApproval: true}, StageNeedsReview},
		// 终态且不存疑：历史挂起标志不该继续占位。
		{"终态+残留审批→结束", StageInput{Status: SessionSucceeded, PendingApproval: true}, StageDone},
		{"终态+残留提问→结束", StageInput{Status: SessionCancelled, PendingQuestion: "旧问题"}, StageDone},
		// 审批与回答同挂时，回答优先：没有答案，批了也跑不下去。
		{"审批+提问→待回答", StageInput{Status: SessionRunning, PendingApproval: true, PendingQuestion: "选哪个"}, StageNeedsAnswer},
		// 排队与受阻：受阻更具体。
		{"受阻压过排队", StageInput{Status: SessionCreated, Queued: true, ReportBlocked: true}, StageBlocked},
		{"created=排队", StageInput{Status: SessionCreated}, StageQueued},
		{"running=执行中", StageInput{Status: SessionRunning}, StageRunning},
	}
	for _, c := range cases {
		if got := StageOf(c.in); got != c.want {
			t.Errorf("%s: 期望 %q，实得 %q（输入 %+v）", c.name, c.want, got, c.in)
		}
	}
}

// TestStageNoEmptyStatus 空状态不得静默落 running——空状态是「没有会话」或「坏数据」，
// 按排队处理（保守：不宣称在执行）。
func TestStageNoEmptyStatus(t *testing.T) {
	if got := StageOf(StageInput{}); got != StageQueued {
		t.Fatalf("空输入期望 %q，实得 %q", StageQueued, got)
	}
}
