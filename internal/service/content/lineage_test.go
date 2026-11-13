package content

import (
	"slices"
	"strings"
	"testing"
	fstest "testing/fstest"

	"github.com/oagentkit/skillkit/pack"
	akskill "github.com/oagentkit/skillkit/skill"
	skill "github.com/oagentkit/skillkit/skill"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
)

// lineageFixture 血缘测试夹具：专家 sec 引用 sop，授予 sec server；技能 sop requires_mcp sec。
func lineageFixture(t *testing.T) (*agents.Snapshot, map[string]*common.ToolManifest) {
	t.Helper()
	fsys := contractFS()
	lib, err := akskill.LoadFromFS(fsys)
	if err != nil {
		t.Fatalf("lib: %v", err)
	}
	def := &agents.AgentDef{Slug: "specialists/sec", Name: "安全", Layer: "expert", Kind: agents.KindStub,
		SkillRefs: []skill.Decl{{Name: "sop"}}, Skills: []string{"sop"},
		Tools:     []agents.ToolGrant{{Server: "sec", Allow: []string{"collect", "undeclared-x"}}},
		Pluggable: boolPtr(false)}
	reg, err := agents.NewRegistry([]*agents.AgentDef{def}, 5)
	if err != nil {
		t.Fatalf("registry: %v", err)
	}
	manifests, _, err := pack.LoadToolManifests(fsys)
	if err != nil {
		t.Fatalf("manifests: %v", err)
	}
	snap := &agents.Snapshot{Reg: reg, Skills: lib,
		SkillsOverride: map[string][]string{"specialists/sec": {"sop", "pod"}},
		MCPDisabled:    map[string]bool{}}
	return snap, manifests
}

// TestBuildLineage 边组装：used_by 覆盖感知、grants、requires_mcp、manifest 挂载。
func TestBuildLineage(t *testing.T) {
	snap, manifests := lineageFixture(t)
	lin := BuildLineage(snap, manifests)
	e := lin.Experts["specialists/sec"]
	if !e.Overridden || !slices.Equal(e.Skills, []string{"pod", "sop"}) {
		t.Fatalf("专家边错误: %+v", e)
	}
	se := lin.Skills["sop"]
	if !slices.Equal(se.UsedBy, []string{"specialists/sec"}) || se.Source != "_shared" || se.Version != "1.1.0" {
		t.Fatalf("技能边错误: %+v", se)
	}
	// pod 只因挂摘被引用——used_by 仍如实记录（覆盖感知语义与旧 inventory 一致）。
	if !slices.Equal(lin.Skills["pod"].UsedBy, []string{"specialists/sec"}) {
		t.Fatalf("pod used_by 错误: %+v", lin.Skills["pod"])
	}
	m := lin.MCPS["sec"]
	if !slices.Equal(m.GrantedBy, []string{"specialists/sec"}) ||
		!slices.Equal(m.Tools, []string{"collect", "undeclared-x"}) ||
		m.Manifest == nil || m.Manifest.Version != "2.0.0" {
		t.Fatalf("MCP 边错误: %+v", m)
	}
	if !slices.Equal(m.UsedBySkills, []string{"sop"}) {
		t.Fatalf("UsedBySkills 错误: %+v", m)
	}
}

// TestFocus 焦点邻接子图：技能焦点含专家与 server，边关系正确；未知焦点 false。
func TestFocus(t *testing.T) {
	snap, manifests := lineageFixture(t)
	lin := BuildLineage(snap, manifests)
	res, ok := lin.Focus("sop", 1)
	if !ok {
		t.Fatal("sop 焦点应存在")
	}
	kinds := map[string]bool{}
	for _, n := range res.Nodes {
		kinds[n.Kind+"_"+n.Name] = true
	}
	if !kinds["expert_specialists/sec"] || !kinds["skill_sop"] || !kinds["server_sec"] {
		t.Fatalf("邻接节点不全: %+v", res.Nodes)
	}
	// 深度 1 不应包含 pod（pod→sec 是另一条边，从 sop 一跳到不了 pod）。
	if kinds["skill_pod"] {
		t.Fatalf("深度 1 不应含 pod: %+v", res.Nodes)
	}
	// 反向：server 焦点能回到专家（谁依赖我）。
	res2, ok := lin.Focus("sec", 2)
	if !ok {
		t.Fatal("sec 焦点应存在")
	}
	names := map[string]bool{}
	for _, n := range res2.Nodes {
		names[n.Kind+"_"+n.Name] = true
	}
	if !names["expert_specialists/sec"] || !names["skill_sop"] || !names["skill_pod"] {
		t.Fatalf("深度 2 邻接不全: %+v", res2.Nodes)
	}
	if _, ok := lin.Focus("nosuch", 1); ok {
		t.Fatal("未知焦点应 false")
	}
}

// TestDiffLineage 版本/成熟度/弃用跃迁、工具面增减、引用边增减；nil 基线=首帧。
func TestDiffLineage(t *testing.T) {
	snap, manifests := lineageFixture(t)
	prev := BuildLineage(snap, manifests)

	// v2：技能 sop 升版 + 弃用；manifest 增删工具；专家改挂 pod。
	fsys := contractFS()
	fsys["_shared/skills/sop/SKILL.md"] = mf("---\nname: sop\ndescription: SOP\nversion: 1.2.0\nmaturity: deprecated\ndeprecated:\n  remove_after: \"2026-01-01\"\n---\n正文")
	libNext, err := akskill.LoadFromFS(fsys)
	if err != nil {
		t.Fatalf("lib2: %v", err)
	}
	def2 := &agents.AgentDef{Slug: "specialists/sec", Name: "安全", Layer: "expert", Kind: agents.KindStub,
		SkillRefs: []skill.Decl{{Name: "pod"}}, Skills: []string{"pod"},
		Tools:     []agents.ToolGrant{{Server: "sec", Allow: []string{"collect"}}},
		Pluggable: boolPtr(false)}
	reg2, err := agents.NewRegistry([]*agents.AgentDef{def2}, 5)
	if err != nil {
		t.Fatalf("registry2: %v", err)
	}
	fsys["k8s/mcp/sec.yaml"] = mf("name: sec\nversion: 2.0.0\ntools:\n  - {name: collect, desc: 采集}\n  - {name: probe, desc: 探测}\n")
	manifests2, _, err := pack.LoadToolManifests(fsys)
	if err != nil {
		t.Fatalf("manifests2: %v", err)
	}
	next := BuildLineage(&agents.Snapshot{Reg: reg2, Skills: libNext}, manifests2)

	impacts := DiffLineage(prev, next)
	byType := map[string][]Impact{}
	for _, im := range impacts {
		byType[im.Type] = append(byType[im.Type], im)
	}
	if len(byType["skill_version_changed"]) != 1 || byType["skill_version_changed"][0].From != "1.1.0" || byType["skill_version_changed"][0].To != "1.2.0" {
		t.Fatalf("版本跃迁 impact 错误: %+v", byType["skill_version_changed"])
	}
	if len(byType["skill_maturity_changed"]) != 1 {
		t.Fatalf("成熟度跃迁 impact 缺失: %+v", byType)
	}
	if len(byType["deprecation"]) != 1 || byType["deprecation"][0].To != "2026-01-01" {
		t.Fatalf("弃用跃迁 impact 错误: %+v", byType["deprecation"])
	}
	tc := byType["tools_changed"]
	// 并集语义：prev 显式授予 undeclared-x 也计入（manifest∪授予），cur 侧它消失 → removed。
	if len(tc) != 1 || !slices.Equal(tc[0].ToolsAdded, []string{"probe"}) ||
		!slices.Equal(tc[0].ToolsRemoved, []string{"inspect", "undeclared-x"}) {
		t.Fatalf("工具面 impact 错误: %+v", tc)
	}
	rc := byType["refs_changed"]
	// prev 里 pod 本就在挂摘覆盖集中（[sop,pod]），cur 回到文件基座 [pod]：只有 sop 被移除。
	// agentkit v0.10.14 起 refs_changed 只填 Skills*（Tools* 不再双写技能名——字段各归其位）。
	if len(rc) != 1 || rc[0].Expert != "specialists/sec" ||
		len(rc[0].ToolsAdded) != 0 || len(rc[0].ToolsRemoved) != 0 ||
		!slices.Equal(rc[0].SkillsRemoved, []string{"sop"}) {
		t.Fatalf("引用边 impact 错误: %+v", rc)
	}
	// 无变化不产出。
	if got := DiffLineage(prev, prev); len(got) != 0 {
		t.Fatalf("同图 diff 应为空: %+v", got)
	}
	// nil 基线（重启首帧）= 无 diff（spec §C2）：不把全量资产报成「(新增)」。
	if got := DiffLineage(nil, next); len(got) != 0 {
		t.Fatalf("首帧应无 impact: %+v", got)
	}
}

func contractFS() fstest.MapFS {
	return fstest.MapFS{
		"_shared/mcp/sec.yaml": mf(strings.Join([]string{
			"name: sec", "version: 1.0.0", "tools:",
			"  - {name: collect, desc: 采集}",
			"  - {name: grep, desc: 检索}",
		}, "\n")),
		"_shared/mcp/ops.yaml":   mf("name: ops\nversion: 1.0.0\ntools:\n  - {name: ping, desc: 探测}\n"),
		"k8s/mcp/sec.yaml":       mf("name: sec\nversion: 2.0.0\ntools:\n  - {name: collect, desc: 采集}\n  - {name: inspect, desc: 巡检}\n"),
		"k8s/mcp/ops.yaml":       mf("name: ops\nversion: 2.0.0\ntools:\n  - {name: ping, desc: 探测}\n"),
		"os-basics/mcp/ops.yaml": mf("name: ops\nversion: 0.9.0\ntools:\n  - {name: ping, desc: 探测}\n"),
		"_shared/skills/sop/SKILL.md": mf(strings.Join([]string{
			"---", "name: sop", "description: SOP", "mode: static", "version: 1.1.0",
			"provides: [diag-flow]",
			"requires_mcp:",
			"  - server: sec", "    min_version: \"1.5.0\"", "    tools: [collect, nosuch-tool]",
			"---", "正文",
		}, "\n")),
		"k8s/skills/pod/SKILL.md": mf("---\nname: pod\ndescription: P\nversion: 0.9.0\nprovides: [diag-flow]\n---\nP"),
	}
}

func boolPtr(b bool) *bool { return &b }

func mf(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }
