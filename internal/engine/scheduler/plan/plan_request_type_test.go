package plan

// 提审 request_type 归一钉（批次六百三十五实弹 sess-1120-vc2ezmxx）：
// kylin-insight-ai 巡检报告缺 request_type 且 requires_approval=true ⇒ 上游
// approval.Submit 空值校验 400 ⇒ 整轮 failed、审批环节永挂「等待审批」。
// 归一函数是纯函数，表驱动钉住「报告缺字段时按 action 推导、最终缺省 plan」。

import (
	"testing"

	"github.com/yi-nology/goagent-kernel/protocol"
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

// 回写钉（提审 400 残余缺口 sess-1126-vdr34ukn）：归一值必须写进 plan.RequestType——
// Gate.Submit 的审批单只读报告字段，只算不写=空值照样 400 打死整轮。
func TestNormalizePlanRequestTypeWritesBack(t *testing.T) {
	cases := []struct {
		name       string
		plan       *protocol.Report
		wantType   string
		wantSource string
	}{
		{"empty-derived-default", &protocol.Report{Recommendation: &protocol.Rec{Action: "weird"}}, "plan", "default"},
		{"empty-derived-tune", &protocol.Report{Recommendation: &protocol.Rec{Action: "tune"}}, "tune", "action"},
		{"empty-derived-diagnosis", &protocol.Report{Recommendation: &protocol.Rec{Action: "none"}}, "diagnosis", "action"},
		{"filled-preserved", &protocol.Report{RequestType: "restart"}, "restart", "report"},
		{"nil-plan-safe", nil, "plan", "default"},
	}
	for _, c := range cases {
		got, src := normalizePlanRequestType(c.plan)
		if got != c.wantType || src != c.wantSource {
			t.Errorf("%s: got (%q,%q), want (%q,%q)", c.name, got, src, c.wantType, c.wantSource)
		}
		if c.plan != nil && c.plan.RequestType != c.wantType {
			t.Errorf("%s: plan.RequestType not written back: %q", c.name, c.plan.RequestType)
		}
	}
}
