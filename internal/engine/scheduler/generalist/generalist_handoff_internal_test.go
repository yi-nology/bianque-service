package generalist

// 交接分诊单测（批次二百零七）：构式判定/空 deps 回落——治理管线本体（planAndApprove）
// 由链路与 e2e GE 段覆盖，此处只钉判定面。

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestIsAdviceHandoffConfirm(t *testing.T) {
	positives := []string{
		"按建议执行：请基于上述评估产出可执行方案并提交审批",
		"好的，发起审批吧",
		"就按方案执行",
		"确认执行",
		"Submit 执行建议",
	}
	for _, in := range positives {
		if !IsAdviceHandoffConfirm(in) {
			t.Fatalf("应判定为交接确认: %q", in)
		}
	}
	negatives := []string{"评估得不错", "为什么这么建议？", "再讲讲第二步", ""}
	for _, in := range negatives {
		if IsAdviceHandoffConfirm(in) {
			t.Fatalf("不应判定为交接确认: %q", in)
		}
	}
}

func TestAdviceHandoffDecisionEmptyDeps(t *testing.T) {
	g := New(fakeCore{deps: &contract.Deps{}})
	// 空 Deps（无 DB/无底稿）：构式命中也不接管，回落既有路由（零漂移路径）。
	if dec := g.AdviceHandoffDecision(t.Context(), &model.Session{SessionID: "sess-test"}, "按建议执行"); dec.Target != "" {
		t.Fatalf("空 deps 不应接管交接: %+v", dec)
	}
}
