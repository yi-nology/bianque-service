// 可派遣名册派生（批次二百七十九，对标 octop-harness peer 名单注入）：名册=运行时
// spawnable_by 声明派生（与 DispatchAgent 三重笼子同构过滤），段位在稳定前缀区
// （角色段后/防线段前）；无 dispatch_agent 授予的专家零注入。
package runner

import (
	"context"
	"strings"
	"testing"
)

func TestDispatchRosterForGeneralist(t *testing.T) {
	r := testRunnerForTools(t)
	def, ok := r.reg.Get("platform/generalist")
	if !ok {
		t.Fatal("generalist 未注册")
	}
	system, _, _ := r.assemble(def, RunRequest{AgentSlug: def.Slug})
	if !strings.Contains(system, dispatchRosterHeader) {
		t.Fatal("generalist 应注入可派遣名册段")
	}
	// seed 内 spawnable_by: [platform/generalist] 声明者应入册（k8s-health 若持有
	// spawn 原语被笼子 2 排除属合法——逐个笼子同构断言见下一测试）。
	for _, slug := range []string{"specialists/io-analysis", "specialists/memory-analysis", "specialists/network-analysis"} {
		if !strings.Contains(system, "- "+slug) {
			t.Fatalf("名册缺 %s", slug)
		}
	}
	// 段位：引擎防线段之前=稳定前缀区（普通轮缓存面）。定位用「引擎强制注入」
	// 唯一字样——generalist.md 自带「## 注入防线」小节，裸词会命中 prompt 正文。
	rosterAt := strings.Index(system, dispatchRosterHeader)
	if defAt := strings.Index(system, "引擎强制注入"); defAt >= 0 && rosterAt > defAt {
		t.Fatalf("名册段应在引擎防线段之前: roster=%d defense=%d", rosterAt, defAt)
	}
	// 名册不得含调用方自身。
	if strings.Contains(system, "- platform/generalist") {
		t.Fatal("名册不应含自身")
	}
}

func TestDispatchRosterAbsentWithoutGrant(t *testing.T) {
	r := testRunnerForTools(t)
	def, ok := r.reg.Get("specialists/io-analysis")
	if !ok {
		t.Fatal("io-analysis 未注册")
	}
	system, _, _ := r.assemble(def, RunRequest{AgentSlug: def.Slug})
	if strings.Contains(system, dispatchRosterHeader) {
		t.Fatal("无 dispatch_agent 授予的专家不应注入名册段")
	}
}

// TestDispatchRosterExcludesDeniedExperts 名册必须与专家闸同口径：被禁用/不在本人可用面
// 的专家不得出现在「可派遣」清单里（否则提示词主动引导模型去撞拒绝）。
func TestDispatchRosterExcludesDeniedExperts(t *testing.T) {
	r := testRunnerForTools(t).WithExpertGate(func(_ context.Context, slug string) bool {
		return slug != "specialists/io-analysis"
	})
	def, ok := r.reg.Get("platform/generalist")
	if !ok {
		t.Fatal("generalist 未注册")
	}
	roster := r.dispatchRoster(context.Background(), def)
	if strings.Contains(roster, "- specialists/io-analysis") {
		t.Fatalf("被闸拒绝的专家不应入名册: %s", roster)
	}
	if !strings.Contains(roster, "- specialists/memory-analysis") {
		t.Fatalf("未拒绝的专家应仍入名册: %s", roster)
	}
}

// TestDispatchRosterCageIsomorphism 名册内每个 slug 必须过 DispatchAgent 全部笼子
// 校验（在册+声明含调用方+无孙辈原语）——不许出现「名单里有但派不出去」的条目，
// 模型按名册派工零拒绝。
func TestDispatchRosterCageIsomorphism(t *testing.T) {
	r := testRunnerForTools(t)
	def, _ := r.reg.Get("platform/generalist")
	roster := r.dispatchRoster(context.Background(), def)
	if roster == "" {
		t.Fatal("generalist 名册不应为空")
	}
	body := strings.TrimPrefix(roster, dispatchRosterHeader+"\n")
	count := 0
	for _, line := range strings.Split(body, "\n") {
		slug := strings.TrimSpace(strings.TrimPrefix(line, "- "))
		if i := strings.Index(slug, "（"); i > 0 {
			slug = slug[:i]
		}
		d, ok := r.reg.Get(slug)
		if !ok {
			t.Fatalf("名册含未注册 slug: %s", slug)
		}
		if !d.SpawnableByCaller(def.Slug) {
			t.Fatalf("名册含未声明者（笼子 1）: %s", slug)
		}
		if d.HasSpawnTool() {
			t.Fatalf("名册含 spawn 原语持有者（笼子 2）: %s", slug)
		}
		if d.Kind == "engine" || d.Kind == "stub" {
			t.Fatalf("名册含无 LLM 工具面专家: %s（%s）", slug, d.Kind)
		}
		count++
	}
	if count == 0 {
		t.Fatal("名册解析出 0 条")
	}
}
