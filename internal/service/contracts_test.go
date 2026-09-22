package service

import (
	"strings"
	"testing"
	"testing/fstest"

	"git.enjoye.top/enjoydream/agentkit/pack"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/skills"
)

// mf 构造 MapFS 文件项。
func mf(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }

// contractFS 清单与技能夹具：_shared 基线（sec）、k8s 整文件覆盖（sec）、k8s/os-basics 同名冲突（ops，字典序 k8s 生效）。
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

// regFor 契约测试用最小注册表：一个专家，技能引用（可带版本区间）+ 工具授予。
func regFor(t *testing.T, refs []agents.SkillRef, grants []agents.ToolGrant) *agents.Registry {
	t.Helper()
	names := make([]string, 0, len(refs))
	for _, r := range refs {
		names = append(names, r.Name)
	}
	locked := false
	def := &agents.AgentDef{Slug: "specialists/sec", Name: "安全", Layer: "expert", Kind: agents.KindStub,
		SkillRefs: refs, Skills: names, Tools: grants, Pluggable: &locked}
	reg, err := agents.NewRegistry([]*agents.AgentDef{def}, 5)
	if err != nil {
		t.Fatalf("registry: %v", err)
	}
	return reg
}

// TestLoadToolManifests 基线/整文件覆盖/包间同名冲突字典序生效/坏清单失败。
func TestLoadToolManifests(t *testing.T) {
	fsys := contractFS()
	fsys["k8s/mcp/broken.yaml"] = mf(":::不是 yaml")
	if _, _, err := pack.LoadToolManifests(fsys); err == nil || !strings.Contains(err.Error(), "broken.yaml") {
		t.Fatalf("坏清单应报错: %v", err)
	}
	delete(fsys, "k8s/mcp/broken.yaml")
	ms, warns, err := pack.LoadToolManifests(fsys)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	// sec：k8s 整文件替换 _shared（inspect 在、grep 不在）。
	sec := ms["sec"]
	if sec == nil || sec.From != "k8s" || sec.Version != "2.0.0" || len(sec.Tools) != 2 {
		t.Fatalf("sec=%+v", sec)
	}
	// ops：两包同名冲突 → 警告 + 字典序 k8s 生效。
	ops := ms["ops"]
	if ops == nil || ops.From != "k8s" || ops.Version != "2.0.0" {
		t.Fatalf("ops 应由字典序 k8s 生效: %+v", ops)
	}
	conflict := false
	for _, w := range warns {
		if strings.Contains(w, `tool_manifest "ops"`) && strings.Contains(w, "同名冲突") {
			conflict = true
		}
	}
	if !conflict {
		t.Fatalf("缺同名冲突警告: %v", warns)
	}
	// 无 mcp 目录 = 无清单，合法。
	if _, ws, err := pack.LoadToolManifests(fstest.MapFS{"k8s/pack.yaml": mf("api_version: 1\n")}); err != nil || len(ws) != 0 {
		t.Fatalf("空 FS 应合法: %v %v", err, ws)
	}
}

// TestReconcileToolContracts 对账全警告级：allow 超集 / min_version 漂移 / conf 未配置 / 技能工具未声明。
func TestReconcileToolContracts(t *testing.T) {
	manifests, _, err := pack.LoadToolManifests(contractFS())
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	lib, err := skills.LoadFromFS(contractFS())
	if err != nil {
		t.Fatalf("lib: %v", err)
	}
	reg := regFor(t, []agents.SkillRef{{Name: "sop"}}, []agents.ToolGrant{
		{Server: "sec", Allow: []string{"collect", "undeclared-x"}, MinVersion: "3.0.0"},
		{Server: "unlisted", Allow: []string{"whatever"}}, // 无清单 → 不对账
	})
	warns := reconcileToolContracts(reg, lib, manifests, map[string]conf.MCPServer{"sec": {Command: []string{"x"}}}, nil)
	join := strings.Join(warns, "\n")
	for _, want := range []string{
		"undeclared-x 未在 tool_manifest 声明",
		`min_version "3.0.0" > tool_manifest "sec" version 2.0.0`,
		"nosuch-tool 未在 tool_manifest 声明",
		`min_version "1.5.0" > tool_manifest "sec" version 2.0.0`,
		`tool_manifest "ops" 存在但 mcp.servers 未配置`,
	} {
		if !strings.Contains(join, want) {
			t.Fatalf("缺警告 %q:\n%s", want, join)
		}
	}
	// 无清单的 server 不对账（现状语义）。
	for _, w := range warns {
		if strings.Contains(w, "unlisted") {
			t.Fatalf("无清单 server 不应对账: %s", w)
		}
	}
}

// TestValidateSkillRanges 区间不满足失败；挂摘覆盖整专家跳过；空区间不约束。
func TestValidateSkillRanges(t *testing.T) {
	lib, err := skills.LoadFromFS(contractFS()) // pod=0.9.0, sop=1.1.0
	if err != nil {
		t.Fatalf("lib: %v", err)
	}
	// 区间不满足 → 失败（错误带期望/实际）。
	reg := regFor(t, []agents.SkillRef{{Name: "pod", Version: ">=1.0.0"}}, nil)
	err = validateSkillRanges(reg, lib, map[string]bool{})
	if err == nil || !strings.Contains(err.Error(), "0.9.0") || !strings.Contains(err.Error(), ">=1.0.0") {
		t.Fatalf("区间不满足应失败: %v", err)
	}
	// 挂摘覆盖 → 整专家跳过（挂摘优先）。
	if err := validateSkillRanges(reg, lib, map[string]bool{"specialists/sec": true}); err != nil {
		t.Fatalf("挂摘覆盖应跳过: %v", err)
	}
	// 满足区间/空区间 → 通过。
	reg2 := regFor(t, []agents.SkillRef{{Name: "pod", Version: ">=0.5.0 <1.0.0"}, {Name: "sop"}}, nil)
	if err := validateSkillRanges(reg2, lib, map[string]bool{}); err != nil {
		t.Fatalf("合法区间不应失败: %v", err)
	}
	// 区间语法非法 → 失败。
	reg3 := regFor(t, []agents.SkillRef{{Name: "pod", Version: "不是区间"}}, nil)
	if err := validateSkillRanges(reg3, lib, map[string]bool{}); err == nil {
		t.Fatal("非法区间应失败")
	}
}

// TestValidatePackDeps 包级前提：技能悬空/区间不满足=失败；mcp 未配置/版本漂移=警告。
func TestValidatePackDeps(t *testing.T) {
	lib, err := skills.LoadFromFS(contractFS())
	if err != nil {
		t.Fatalf("lib: %v", err)
	}
	manifests, _, err := pack.LoadToolManifests(contractFS())
	if err != nil {
		t.Fatalf("manifests: %v", err)
	}
	conf := map[string]conf.MCPServer{"sec": {Command: []string{"x"}}}
	metas := []agents.PackMeta{{Dir: "k8s", DependsOn: &agents.PackDepends{
		Skills: []agents.SkillRef{{Name: "ghost"}},
	}}}
	if _, err := validatePackDeps(metas, lib, manifests, conf); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("悬空技能应失败: %v", err)
	}
	metas[0].DependsOn.Skills = []agents.SkillRef{{Name: "pod", Version: ">=1.0.0"}}
	if _, err := validatePackDeps(metas, lib, manifests, conf); err == nil || !strings.Contains(err.Error(), "区间") {
		t.Fatalf("区间不满足应失败: %v", err)
	}
	metas[0].DependsOn = &agents.PackDepends{
		Skills: []agents.SkillRef{{Name: "sop", Version: ">=1.0.0"}},
		MCP:    []agents.PackMCPDep{{Name: "nomcp", MinVersion: "1.0.0"}, {Name: "sec", MinVersion: "3.0.0"}},
	}
	warns, err := validatePackDeps(metas, lib, manifests, conf)
	if err != nil {
		t.Fatalf("合法前提不应失败: %v", err)
	}
	join := strings.Join(warns, "\n")
	if !strings.Contains(join, `depends_on mcp "nomcp" 未在 mcp.servers 配置`) ||
		!strings.Contains(join, `min_version "3.0.0" > tool_manifest "sec" version 2.0.0`) {
		t.Fatalf("缺警告: %s", join)
	}
}

// TestProvidesDupWarn 跨技能重复 provides → 警告。
func TestProvidesDupWarn(t *testing.T) {
	lib, err := skills.LoadFromFS(contractFS()) // sop 与 pod 都 provides [diag-flow]
	if err != nil {
		t.Fatalf("lib: %v", err)
	}
	warns := providesDupWarn(lib)
	if len(warns) != 1 || !strings.Contains(warns[0], `"diag-flow"`) {
		t.Fatalf("应报 diag-flow 重复: %v", warns)
	}
}
