// 路由治理面的纯函数补测（补 pkgcov ratchet 里 agents 的 77.8% vs 基线 79.4%）。
//
// 这一批覆盖的是**路由事实源**的零覆盖纯函数：词边界三判（Boundary/Except）、
// 内置硬规则基座、调度策略指针语义、硬规则回落、路由角色显式判定。
// 它们的共同点：判据面是「字面量/优先级/显式声明」——错一条就把用户输入派到
// 错的专家或错的处置策略上，且错了不报错（静默跑偏），所以必须有判据。
package agents

import (
	"testing"
)

func routingIntPtr(v int) *int    { return &v }
func routingBoolPtr(v bool) *bool { return &v }

func TestRoutingBoundaryVariants(t *testing.T) {
	// 拉丁词边界：kill 不得命中 skill / killed（否则「加载 skill 失败」会误触处置）
	if !KeywordHitBoundary("kill the process", "kill") {
		t.Error("独立 kill 应命中词边界")
	}
	if KeywordHitBoundary("skill loading failed", "kill") {
		t.Error("skill 不得被 kill 的词边界命中")
	}
	if KeywordHitBoundary("killed process", "kill") {
		t.Error("killed 不得被 kill 的词边界命中")
	}
	// 中文语境不受边界影响
	if !KeywordHitBoundary("执行 kill 进程", "kill") {
		t.Error("中文语境下的 kill 应命中")
	}
	// mask 构式：命中落在排除短语内部时该处作废（问句「怎么执行」不是下达指令）
	if KeywordHitBoundaryExcept("怎么执行这个脚本", "执行", []string{"怎么执行"}) {
		t.Error("命中落在 mask 短语内部时该处应作废")
	}
	if !KeywordHitBoundaryExcept("请执行这个脚本", "执行", []string{"怎么执行"}) {
		t.Error("mask 之外的执行指令应命中")
	}
}

func TestDefaultHardRulesBuiltInBase(t *testing.T) {
	rules := DefaultHardRules()
	if len(rules) != 1 {
		t.Fatalf("内置硬规则条数 = %d，期望 1", len(rules))
	}
	r := rules[0]
	if r.Priority != "P1" {
		t.Errorf("内置硬规则优先级 = %q，期望 P1", r.Priority)
	}
	if r.Target != "workflow/fault-diagnosis" {
		t.Errorf("内置硬规则目标 = %q，期望 workflow/fault-diagnosis", r.Target)
	}
	if r.Reason == "" {
		t.Error("内置硬规则缺 reason（理由面是契约）")
	}
	has := func(xs []string, want string) bool {
		for _, x := range xs {
			if x == want {
				return true
			}
		}
		return false
	}
	if !has(r.Keywords, "执行") {
		t.Errorf("内置硬规则 keywords 未含 执行：%v", r.Keywords)
	}
	if !has(r.BoundaryKeywords, "kill") {
		t.Errorf("内置硬规则 boundary_keywords 未含 kill：%v", r.BoundaryKeywords)
	}
	if !has(r.Excludes, "怎么执行") || !has(r.Excludes, "可执行") {
		t.Errorf("内置硬规则 excludes 缺问句/名词性短语：%v", r.Excludes)
	}
}

func TestDispatchPolicyEffectivePointerSemantics(t *testing.T) {
	def := DispatchPolicy{SameDomainFailover: routingIntPtr(2), CrossDomain: routingBoolPtr(true)}

	// 未声明 ⇒ 回落表级缺省
	got := DispatchPolicy{}.Effective(def)
	if got.SameDomainFailover == nil || *got.SameDomainFailover != 2 {
		t.Errorf("未声明时同域改派 = %v，期望回落表级 2", got.SameDomainFailover)
	}
	if got.CrossDomain == nil || !*got.CrossDomain {
		t.Errorf("未声明时跨域 = %v，期望回落表级 true", got.CrossDomain)
	}

	// 已声明 ⇒ 条目优先（含显式关闭 0）
	got = DispatchPolicy{SameDomainFailover: routingIntPtr(0), CrossDomain: routingBoolPtr(false)}.Effective(def)
	if got.SameDomainFailover == nil || *got.SameDomainFailover != 0 {
		t.Errorf("显式关闭 0 被表级覆盖 = %v（显式声明须优先）", got.SameDomainFailover)
	}
	if got.CrossDomain == nil || *got.CrossDomain {
		t.Errorf("显式跨域=false 被表级覆盖 = %v（显式声明须优先）", got.CrossDomain)
	}

	// Resolved：代码缺省同域一次；负值归零
	if n, cross := (DispatchPolicy{}).Resolved(); n != 1 || cross {
		t.Errorf("缺省 Resolved = (%d, %v)，期望 (1, false)", n, cross)
	}
	if n, cross := (DispatchPolicy{SameDomainFailover: routingIntPtr(3), CrossDomain: routingBoolPtr(true)}).Resolved(); n != 3 || !cross {
		t.Errorf("显式 Resolved = (%d, %v)，期望 (3, true)", n, cross)
	}
	if n, _ := (DispatchPolicy{SameDomainFailover: routingIntPtr(-1)}).Resolved(); n != 0 {
		t.Errorf("负值 Resolved = %d，期望归零", n)
	}
}

func TestRoutingTableEffectiveHardRulesFallback(t *testing.T) {
	// 未装载领域包硬规则 ⇒ 用内置基座
	got := (&RoutingTable{}).EffectiveHardRules()
	if len(got) != 1 || got[0].Priority != "P1" {
		t.Errorf("回落内置硬规则 = %v，期望内置 P1 基座", got)
	}
	// 领域包声明优先
	declared := []HardRule{{Priority: "P0", Target: "workflow/custom"}}
	got = (&RoutingTable{HardRules: declared}).EffectiveHardRules()
	if len(got) != 1 || got[0].Priority != "P0" {
		t.Errorf("声明优先未生效 = %v，期望 P0", got)
	}
}

func TestIsRoutingSlugExplicitOnly(t *testing.T) {
	if !IsRoutingSlug(RoutingGeneralistSlug) {
		t.Errorf("%q 应是路由角色", RoutingGeneralistSlug)
	}
	if !IsRoutingSlug(RoutingSchedulerSlug) {
		t.Errorf("%q 应是路由角色", RoutingSchedulerSlug)
	}
	if IsRoutingSlug("") {
		t.Error("空 slug 不是路由角色（缺信息时不得让闸随机生效）")
	}
	if IsRoutingSlug("other/expert") {
		t.Error("普通专家 slug 不该是路由角色")
	}
	list := RoutingSlugList()
	if len(list) != 2 || list[0] != RoutingGeneralistSlug || list[1] != RoutingSchedulerSlug {
		t.Errorf("路由角色清单 = %v，期望声明序两张", list)
	}
}
