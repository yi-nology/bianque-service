package runner

// 段名前后端契约测试（批次二百九十六，差距审计 P1-5）：ContextCompositionBar 的
// SEGMENTS 键集合与 runner 装配面可产出段名集合**双向**相等——纯注释约定（「键与
// assembleSegs 单源对齐」）曾致三段（custom_instruction/skills_pinned/artifacts）
// 静默丢渲染（构成条丢段温水漂移，2026-10-11 差距审计实锤）。双向语义：
//   - 后端集合 ⊆ 前端键：后端加段必须同步前端（丢渲染=占比失真）；
//   - 前端键 ⊆ 后端集合：前端臆造段=死配置（永远不渲染的段位表噪音）。
// 同测覆盖：真实 assembleSegs 运行产出的段名⊆契约集合（段名改名即红）。

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// compositionSegContract 装配面段名全集（14 段）：assembleSegs 的 seg.add 各点 +
// Run 里 ctxSegs 追加（todo/tools）+ 批次二百七十九 dispatch_roster。新段在此登记
// 的同时必须同步 ContextCompositionBar.tsx SEGMENTS（本测试钉死）。
var compositionSegContract = []string{
	"artifacts", "custom_instruction", "defense", "dispatch_roster", "env_notes",
	"memory", "prompt", "query", "skills", "skills_list", "skills_pinned",
	"soul", "todo", "tools",
}

func TestCompositionSegContract(t *testing.T) {
	// 前端 SEGMENTS 键解析（文件路径=测试工作目录=包目录，三级上溯到仓根）。
	raw, err := os.ReadFile("../../../web/src/components/session/ContextCompositionBar.tsx")
	if err != nil {
		t.Fatalf("读前端构成条失败: %v", err)
	}
	re := regexp.MustCompile(`\{\s*key:\s*'([a-z_]+)'`)
	frontKeys := re.FindAllStringSubmatch(string(raw), -1)
	front := map[string]bool{}
	for _, m := range frontKeys {
		front[m[1]] = true
	}
	if len(front) == 0 {
		t.Fatal("SEGMENTS 键解析为空（正则与前端形态漂移？）")
	}
	back := map[string]bool{}
	for _, k := range compositionSegContract {
		back[k] = true
	}

	var missing, dead []string
	for k := range back {
		if !front[k] {
			missing = append(missing, k)
		}
	}
	for k := range front {
		if !back[k] {
			dead = append(dead, k)
		}
	}
	slices.Sort(missing)
	slices.Sort(dead)
	if len(missing) > 0 {
		t.Errorf("后端段名前端缺渲染（构成条丢段）: %v", missing)
	}
	if len(dead) > 0 {
		t.Errorf("前端臆造段（死配置）: %v", dead)
	}

	// 真实装配面产出 ⊆ 契约集合（段名改名即红）。
	r := testRunnerForTools(t)
	def, ok := r.reg.Get("specialists/io-analysis")
	if !ok {
		t.Fatal("io-analysis 未注册")
	}
	_, _, _, segs := r.assembleSegs(def, RunRequest{AgentSlug: def.Slug, Host: "h1",
		CustomInstruction: "设定", PinnedSkills: []string{"brainstorming"}})
	for k := range segs {
		if !back[k] && k != "skills" { // skills 段在有钉选时可能出现变体键，契约面收 skills
			t.Errorf("assembleSegs 产出契约外段名 %q（请登记 compositionSegContract 并同步前端）", k)
		}
	}
	// 契约集合里的 query 在 assembleSegs 一定产出（query 段恒在）。
	if _, ok := segs["query"]; !ok {
		t.Error("query 段应恒产出")
	}
	if !strings.Contains(strings.Join(compositionSegContract, ","), "query") {
		t.Fatal("契约集合应含 query")
	}
}
