package plan

// 提审 request_type 归一钉（批次六百三十五实弹 sess-1120-vc2ezmxx）：
// kylin-insight-ai 巡检报告缺 request_type 且 requires_approval=true ⇒ 上游
// approval.Submit 空值校验 400 ⇒ 整轮 failed、审批环节永挂「等待审批」。
// 归一函数是纯函数，表驱动钉住「报告缺字段时按 action 推导、最终缺省 plan」。

import (
	"testing"

	"github.com/oagentkit/goagent-kernel/protocol"
)

func TestNormalizedRequestType(t *testing.T) {
	cases := []struct {
		name       string
		plan       *protocol.Report
		want       string
		wantSource string
	}{
		{"nil-plan", nil, "plan", "default"},
		{"report-value", &protocol.Report{RequestType: "diagnosis"}, "diagnosis", "report"},
		{"report-trim", &protocol.Report{RequestType: "  tune  "}, "tune", "report"},
		{"blank-falls-through", &protocol.Report{RequestType: "   "}, "plan", "default"},
		{"action-tune", &protocol.Report{Recommendation: &protocol.Rec{Action: "tune"}}, "tune", "action"},
		{"action-kill-and-restart-case-insensitive", &protocol.Report{Recommendation: &protocol.Rec{Action: "Kill_And_Restart"}}, "tune", "action"},
		{"action-none", &protocol.Report{Recommendation: &protocol.Rec{Action: "none"}}, "diagnosis", "action"},
		{"action-unknown", &protocol.Report{Recommendation: &protocol.Rec{Action: "weird"}}, "plan", "default"},
		{"report-wins-over-action", &protocol.Report{RequestType: "tune", Recommendation: &protocol.Rec{Action: "none"}}, "tune", "report"},
	}
	for _, c := range cases {
		got, src := normalizedRequestType(c.plan)
		if got != c.want || src != c.wantSource {
			t.Errorf("%s: got (%q,%q), want (%q,%q)", c.name, got, src, c.want, c.wantSource)
		}
	}
}
