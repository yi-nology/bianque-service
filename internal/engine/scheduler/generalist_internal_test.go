package scheduler

// 通用评估流内部单元测试（批次一百八十三 双轨）：任务性质词面扫描、槽位归一、
// 改派判据与评估模式提醒的纯函数契约。

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/intent"

	"github.com/yi-nology/agent-harness/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// newInternalFixture 最小调度器（assessModeNote 只触及 Reg/Chains，无 DB/Runner 依赖）。
func newInternalFixture(t *testing.T) *Scheduler {
	t.Helper()
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	chain := "workflow/k8s-cluster-audit"
	return New(contract.Deps{Reg: reg, Bus: eventbus.New(),
		Chains: map[string]*agents.ChainDef{chain: {Slug: chain}}})
}

func TestAssessCueScan(t *testing.T) {
	cases := []struct {
		input      string
		wantCue    string
		wantStrong bool
		wantOK     bool
	}{
		{"能不能通过自然语言对话配置gitlab凭证", "能不能", true, true},
		{"评估一下把日志迁移到 ClickHouse 的可行性", "可行性", true, true},
		{"etcd 频繁告警有没有办法根治", "有没有办法", true, true},
		{"这类问题该怎么处理", "怎么处理", false, true},
		{"磁盘满了怎么清理", "", false, false}, // 无构式词：域问题照旧
		{"不要评估这个方案", "", false, false}, // 否定守门
	}
	for _, c := range cases {
		cue, strong, ok := intent.AssessCue(c.input)
		if ok != c.wantOK || (ok && (cue != c.wantCue || strong != c.wantStrong)) {
			t.Errorf("intent.AssessCue(%q) = (%q,%v,%v) 期望 (%q,%v,%v)",
				c.input, cue, strong, ok, c.wantCue, c.wantStrong, c.wantOK)
		}
	}
}

func TestAssessNatureSlotAndStrength(t *testing.T) {
	s, ok := intent.AssessNatureSlot("看看有没有办法把 gitlab 凭证配到平台")
	if !ok || s.Value != contract.TaskNatureAssess || s.Source != "keyword" || s.Evidence != "有没有办法" {
		t.Fatalf("intent.AssessNatureSlot 词面槽位不符: %+v ok=%v", s, ok)
	}
	if !intent.AssessStrong(contract.Slots{contract.SlotTask: s}) {
		t.Fatal("强构式槽位应判 strong")
	}
	weak, _ := intent.AssessNatureSlot("这个该怎么弄")
	if intent.AssessStrong(contract.Slots{contract.SlotTask: weak}) {
		t.Fatal("弱构式不得判 strong")
	}
	if !intent.AssessAny(contract.Slots{contract.SlotTask: weak}) {
		t.Fatal("弱构式应判 intent.AssessAny")
	}
	// 方案意图在场：评估改派让位（「能不能给个修复方案」归故障链）
	plan := contract.Slots{contract.SlotTask: s, contract.SlotPlan: {Value: "true", Source: "keyword", Evidence: "修复方案"}}
	if intent.AssessStrong(plan) || intent.AssessAny(plan) {
		t.Fatal("want_plan 在场不得改派评估流")
	}
}

func TestLLMTaskSlotEnum(t *testing.T) {
	if s, ok := intent.LLMTaskSlot(" assess "); !ok || s.Value != contract.TaskNatureAssess || s.Source != "llm" {
		t.Fatalf("合法枚举应通过: %+v ok=%v", s, ok)
	}
	if _, ok := intent.LLMTaskSlot("diagnose"); ok {
		t.Fatal("越界枚举应丢弃（幻觉防护）")
	}
}

func TestAssessModeNoteScopes(t *testing.T) {
	assess := contract.Slots{contract.SlotTask: {Value: contract.TaskNatureAssess, Source: "llm"}}
	cases := []struct {
		name string
		dec  contract.Decision
		want bool
	}{
		{"域专家+评估槽", contract.Decision{Target: "specialists/io-analysis", Slots: assess}, true},
		{"clarify 不声明", contract.Decision{Target: "specialists/io-analysis", Action: "clarify", Slots: assess}, false},
		{"generalist 自身不声明", contract.Decision{Target: contract.TargetGeneralist, Slots: assess}, false},
		{"self 不声明", contract.Decision{Target: contract.TargetSelf, Slots: assess}, false},
		{"故障链不声明", contract.Decision{Target: contract.TargetFault, Slots: assess}, false},
		{"巡检不声明", contract.Decision{Target: contract.TargetPatrol, Slots: assess}, false},
		{"链锚点不声明", contract.Decision{Target: "workflow/k8s-cluster-audit", Slots: assess}, false},
		{"无评估槽不声明", contract.Decision{Target: "specialists/io-analysis"}, false},
	}
	for _, c := range cases {
		if got := newInternalFixture(t).Generalist().AssessModeNote(c.dec); (got != "") != c.want {
			t.Errorf("%s: assessModeNote 有无=%v 期望 %v", c.name, got != "", c.want)
		}
	}
}
