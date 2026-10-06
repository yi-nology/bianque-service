// 轨道标记测试（批次一百九十六 R3 主件）：无确定性承接落点（generalist/self/websearch/空）
// =general；其余（领域专家/链/引擎编排面）=deterministic。
package scheduler

import "testing"

func TestDecisionTrack(t *testing.T) {
	cases := map[string]string{
		TargetGeneralist:           TrackGeneral,
		TargetSelf:                 TrackGeneral,
		TargetWebSearch:            TrackGeneral,
		"":                         TrackGeneral,
		"workflow/fault-diagnosis": TrackDeterministic,
		"specialists/k8s-health":   TrackDeterministic,
		"platform/explore":         TrackDeterministic,
	}
	for target, want := range cases {
		if got := DecisionTrack(target); got != want {
			t.Fatalf("%q: got %s want %s", target, got, want)
		}
	}
}
