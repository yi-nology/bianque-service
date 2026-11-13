// 轨道标记测试（批次一百九十六 R3 主件）：无确定性承接落点（generalist/self/websearch/空）
// =general；其余（领域专家/链/引擎编排面）=deterministic。
package intent

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

func TestDecisionTrack(t *testing.T) {
	cases := map[string]string{
		contract.TargetGeneralist:  contract.TrackGeneral,
		contract.TargetSelf:        contract.TrackGeneral,
		contract.TargetWebSearch:   contract.TrackGeneral,
		"":                         contract.TrackGeneral,
		"workflow/fault-diagnosis": contract.TrackDeterministic,
		"specialists/k8s-health":   contract.TrackDeterministic,
		"platform/explore":         contract.TrackDeterministic,
	}
	for target, want := range cases {
		if got := contract.DecisionTrack(target); got != want {
			t.Fatalf("%q: got %s want %s", target, got, want)
		}
	}
}
