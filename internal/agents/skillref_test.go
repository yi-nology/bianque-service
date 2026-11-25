package agents

import (
	"strings"
	"testing"
	"testing/fstest"

	"gopkg.in/yaml.v3"
)

// skillFS 在最小双包布局上叠技能资产与结构化引用（Phase A 夹具）。
func skillFS() fstest.MapFS {
	fs := packFS()
	fs["os-basics/skills/alpha/SKILL.md"] = mf("---\nname: alpha\ndescription: A\n---\nA")
	fs["os-basics/skills/beta/SKILL.md"] = mf("---\nname: beta\ndescription: B\n---\nB")
	fs["os-basics/disk/agent.yaml"] = mf(strings.Join([]string{
		"slug: specialists/disk",
		"name: 磁盘",
		"layer: expert",
		"kind: stub",
		"pluggable: false",
		"route_priority: P6",
		"route_group: storage",
		"symptoms: [磁盘满]",
		"skills:",
		"  - name: alpha",
		"    version: \">=1.0.0 <2.0.0\"",
		"  - beta",
		"  - name: ghost",
		"    optional: true",
		"",
	}, "\n"))
	return fs
}

// TestSkillRefUnmarshalForms 裸串与映射混排；派生名字列表含映射引用。
func TestSkillRefUnmarshalForms(t *testing.T) {
	var def AgentDef
	raw := "slug: specialists/x\nname: X\nlayer: expert\nskills:\n  - alpha\n  - {name: beta, version: \">=1.0.0\", optional: true}\n"
	if err := yaml.Unmarshal([]byte(raw), &def); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(def.SkillRefs) != 2 {
		t.Fatalf("SkillRefs=%+v", def.SkillRefs)
	}
	if def.SkillRefs[0].Name != "alpha" || def.SkillRefs[0].Version != "" || def.SkillRefs[0].Optional {
		t.Fatalf("裸串引用解析错误: %+v", def.SkillRefs[0])
	}
	if def.SkillRefs[1].Name != "beta" || def.SkillRefs[1].Version != ">=1.0.0" || !def.SkillRefs[1].Optional {
		t.Fatalf("映射引用解析错误: %+v", def.SkillRefs[1])
	}
	def.deriveSkills()
	if strings.Join(def.Skills, ",") != "alpha,beta" {
		t.Fatalf("派生名字列表错误: %v", def.Skills)
	}
}

// TestSkillRefOptionalMissing optional 缺失 → 警告 + 剔出有效集；非 optional 缺失 → 失败。
func TestSkillRefOptionalMissing(t *testing.T) {
	reg, _, _, warns := load(t, skillFS(), 5)
	def, _ := reg.Get("specialists/disk")
	if strings.Join(def.Skills, ",") != "alpha,beta" {
		t.Fatalf("有效集应剔除 optional 缺失项: %v", def.Skills)
	}
	found := false
	for _, w := range warns {
		if strings.Contains(w, "optional 技能") && strings.Contains(w, "ghost") {
			found = true
		}
	}
	if !found {
		t.Fatalf("缺 optional 缺失警告: %v", warns)
	}

	bad := skillFS()
	bad["os-basics/disk/agent.yaml"] = mf("slug: specialists/disk\nname: 磁盘\nlayer: expert\nkind: stub\nskills: [nosuch]\n")
	if _, err := LoadExperts(bad, 5); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("非 optional 缺失应失败: %v", err)
	}
}

// TestPackMCPDirNotExpert Phase B 契约清单目录（<包>/mcp/）不得被当专家目录扫描
// （回归：骨架包带 mcp/ 拷入 experts/ 曾致 reload 400「mcp/agent.yaml 不存在」）。
func TestPackMCPDirNotExpert(t *testing.T) {
	fs := skillFS()
	fs["os-basics/mcp/security-assistant.yaml"] = mf("name: security-assistant\nversion: 1.0.0\ntools:\n  - {name: grep_file, desc: 检索}\n")
	reg, _, _, _ := load(t, fs, 5)
	if _, ok := reg.Get("mcp"); ok {
		t.Fatal("mcp 不应注册为专家 slug")
	}
}

// TestPackRuntimeDirNotExpert 包自带运行时代码目录（<包>/runtime/，kylin-insight v0.7.x）
// 不得被当专家目录扫描（批697：hub 包新增 runtime/ 时 43 升级报
// 「kylin-insight/runtime: open .../agent.yaml: no such file or directory」）。
func TestPackRuntimeDirNotExpert(t *testing.T) {
	fs := skillFS()
	fs["os-basics/runtime/cmd/kylin-insight-mcp/main.go"] = mf("package main\n")
	fs["os-basics/bin/README"] = mf("binary drop dir\n")
	fs["os-basics/data/.keep"] = mf("")
	reg, _, _, _ := load(t, fs, 5)
	for _, slug := range []string{"runtime", "bin", "data"} {
		if _, ok := reg.Get(slug); ok {
			t.Fatalf("%s 不应注册为专家 slug", slug)
		}
	}
}
