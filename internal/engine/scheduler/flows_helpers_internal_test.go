package scheduler

// 专家调度面 → 终报大纲档位（批次二百二十四）：消费型专家（route_group=tooling，
// 工作对象是外部系统数据面而非主机/集群故障）终报走直答大纲；非 tooling 组
// （storage/system 等真实采集专家）保持诊断档零漂移；链目标（不入路由表）与
// Reg 缺席（降级装配）均 false 不误设档。真 seed 装配路由表（LoadExperts 先例：
// routing 私有，跨包唯一注入缝）。
//
// 编排面那半（GuidanceReport 的档位装配）随编排簇下沉，见
// internal/engine/scheduler/flow/flows_helpers_internal_test.go。

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

func TestToolingDispatchAnswerProfile(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatal(err)
	}
	s := New(contract.Deps{Reg: out.Reg})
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
	if New(contract.Deps{}).Dispatcher().ToolingDispatch("imports/zentao-pm-analyst") {
		t.Fatal("Reg 缺席应判 false（降级行为）")
	}
}
