package scheduler

// 引导话术形态档（批次二百一十七追加一）：guidanceReport 是消歧/链不可用/P5 自答
// 共用构造器——单点设 answer 档，全调用位同批生效；此处钉构造与渲染形态。

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"github.com/yi-nology/agent-harness/protocol"
)

func TestGuidanceReportAnswerProfile(t *testing.T) {
	r := guidanceReport("检测对象：无（概念类问题）",
		"概念/操作方法类问题：未接入公开资料检索，请描述具体主机问题",
		"P5 自答：引导话术")
	if r.Profile != protocol.ProfileAnswer {
		t.Fatalf("引导话术应落 answer 档: %q", r.Profile)
	}
	out := protocol.Render(r)
	if !strings.Contains(out, "**结论**：概念/操作方法类问题") {
		t.Fatalf("结论应直出: %q", out)
	}
	// 引导声位轻装（批次二百六十一）：guidance 声位 markdown 不出 agent 标题/置信度/
	// 内部小结（对话回复不是报告；小结运维语义留 JSON）。
	for _, ban := range []string{"## ", "**置信度**", "**小结**"} {
		if strings.Contains(out, ban) {
			t.Fatalf("引导声位不应含 %q: %q", ban, out)
		}
	}
	// 引导话术的 symptom 是元数据占位（检测对象/接入对象），直答大纲不显形。
	if strings.Contains(out, "**现象**") || strings.Contains(out, "未决项与置信度") {
		t.Fatalf("answer 档不应渲染诊断段: %q", out)
	}
}

// TestToolingDispatchAnswerProfile tooling 组直派落 answer 档（批次二百三十二）：数据
// 消费型专家（route_group=tooling，工作对象是外部系统数据面而非主机/集群故障）终报
// 走直答大纲；非 tooling 组（storage/system 等真实采集专家）保持诊断档零漂移；链目标
// （不入路由表）与 Reg 缺席（降级装配）均 false 不误设档。真 seed 装配路由表
// （LoadExperts 先例：routing 私有，跨包唯一注入缝）。
func TestToolingDispatchAnswerProfile(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatal(err)
	}
	s := New(Deps{Reg: out.Reg})
	if !s.Dispatcher().ToolingDispatch("imports/zentao-pm-analyst") {
		t.Fatal("tooling 组专家（zentao-pm-analyst）应判 true")
	}
	if !s.Dispatcher().ToolingDispatch("platform/report-assistant") {
		t.Fatal("tooling 组专家（report-assistant）应判 true")
	}
	if s.Dispatcher().ToolingDispatch("specialists/memory-analysis") {
		t.Fatal("system 组专家应判 false（保持诊断档）")
	}
	if s.Dispatcher().ToolingDispatch("workflow/fault-diagnosis") {
		t.Fatal("链目标不在路由表应判 false")
	}
	if s.Dispatcher().ToolingDispatch("") {
		t.Fatal("空 slug 应判 false")
	}
	// Reg 缺席（降级装配）：不误设档。
	if New(Deps{}).Dispatcher().ToolingDispatch("imports/zentao-pm-analyst") {
		t.Fatal("Reg 缺席应判 false（降级行为）")
	}
}
