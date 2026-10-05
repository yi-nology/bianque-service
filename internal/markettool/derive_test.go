package markettool

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// deriveExpertPack 纯函数面：闭包合成（临时目录/文件断言；安装管线在 install_test 走实弹）。

// writeExpertPack 整包 fixture：两专家（e1 带技能/变更/mcp 授权，e2 纯 stub）+
// 链 + 消歧 + 无关变更块 + analyzers 两条目——闭包测试基座。
func writeExpertPack(t *testing.T, root, name string) string {
	t.Helper()
	p := filepath.Join(root, name)
	mk := func(rel, content string) {
		path := filepath.Join(p, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk("pack.yaml", fmt.Sprintf("api_version: 1\nname: %s\nversion: 1.2.3\ndescription: 测试包\n", name))
	mk("provenance.json", `{"base_url":"https://github.com/yi-nology/bianque-hub"}`)
	mk("chain.yaml", "slug: workflow/test-chain\nname: 测试链\nroute_priority: P2\nsteps:\n  - agent: imports/e1\n")
	mk("disambiguation.yaml", "disambiguation: []\n")
	mk("changes/other.yaml", "api_version: 1\nslug: other-change\ntitle: 不相关\nrequest_type: rollback\nrisk: 2\ncommands: [\"ls\"]\n")
	mk("changes/e1-rollback.yaml", "api_version: 1\nslug: e1-rollback\ntitle: E1 回滚\nrequest_type: rollback\nrisk: 2\ncommands: [\"ls\"]\n")
	mk("mcp/testmcp.yaml", "name: testmcp\nversion: 1.0.0\ntools:\n  - name: ping\n")
	mk("skills/e1-skill/SKILL.md", "---\nname: e1-skill\ndescription: E1 技能\nversion: 0.1.0\nprovides_changes:\n  - e1-rollback\n---\n正文")
	mk("skills/shared-skill/SKILL.md", "---\nname: shared-skill\ndescription: 无人挂\nversion: 0.1.0\n---\n正文")
	mk("e1/agent.yaml", "slug: imports/e1\nname: E1 专家\nkind: llm\ntemperature: 0.2\nprompt_file: prompt.md\nskills:\n  - e1-skill\ntools:\n  - server: testmcp\n    allow: [ping]\n  - server: ask-ops\n    allow: []\nroute_priority: P2\n")
	mk("e1/prompt.md", "E1 prompt")
	mk("e2/agent.yaml", "slug: imports/e2\nname: E2 专家\nkind: stub\nroute_priority: P3\n")
	mk("analyzers.yaml", "analyzers:\n  - slug: imports/e1\n    groups: [t1]\n  - slug: imports/e2\n    groups: [t2]\n")
	return p
}

func TestDeriveExpertPackClosure(t *testing.T) {
	root := t.TempDir()
	packDir := writeExpertPack(t, root, "demo")
	dir, name, cleanup, err := deriveExpertPack(packDir, "e1", "https://github.com/yi-nology/bianque-hub")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if name != "demo.e1" {
		t.Fatalf("派生名应 demo.e1，得到 %s", name)
	}
	// 专家目录全量
	for _, rel := range []string{"e1/agent.yaml", "e1/prompt.md"} {
		if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
			t.Fatalf("缺 %s: %v", rel, err)
		}
	}
	// 技能闭包：只带挂载技能
	if _, err := os.Stat(filepath.Join(dir, "skills/e1-skill/SKILL.md")); err != nil {
		t.Fatal("应携带 e1-skill")
	}
	if _, err := os.Stat(filepath.Join(dir, "skills/shared-skill/SKILL.md")); err == nil {
		t.Fatal("未挂载技能不得携带")
	}
	// 变更块闭包：只带 provides_changes 引用
	if _, err := os.Stat(filepath.Join(dir, "changes/e1-rollback.yaml")); err != nil {
		t.Fatal("应携带 e1-rollback")
	}
	if _, err := os.Stat(filepath.Join(dir, "changes/other.yaml")); err == nil {
		t.Fatal("未引用变更块不得携带")
	}
	// mcp 契约只带包内有的（ask-ops 宿主侧无文件，不产生壳）
	if _, err := os.Stat(filepath.Join(dir, "mcp/testmcp.yaml")); err != nil {
		t.Fatal("应携带 testmcp 契约")
	}
	if _, err := os.Stat(filepath.Join(dir, "mcp/ask-ops.yaml")); err == nil {
		t.Fatal("宿主侧 server 不得有契约文件")
	}
	// 包级资产不带
	for _, rel := range []string{"chain.yaml", "disambiguation.yaml", "README.md", "CHANGELOG.md"} {
		if _, err := os.Stat(filepath.Join(dir, rel)); err == nil {
			t.Fatalf("%s 不得携带", rel)
		}
	}
	// analyzers 单条目
	araw, _ := os.ReadFile(filepath.Join(dir, "analyzers.yaml"))
	var an struct {
		Analyzers []struct {
			Slug string `yaml:"slug"`
		} `yaml:"analyzers"`
	}
	if err := yaml.Unmarshal(araw, &an); err != nil || len(an.Analyzers) != 1 || an.Analyzers[0].Slug != "imports/e1" {
		t.Fatalf("analyzers 应恰含 imports/e1 一条: %s %v %+v", araw, err, an.Analyzers)
	}
	// 合成 pack.yaml
	var m struct {
		Name       string `yaml:"name"`
		Version    string `yaml:"version"`
		APIVersion int    `yaml:"api_version"`
		Provides   struct {
			Experts []string `yaml:"experts"`
			Skills  []string `yaml:"skills"`
		} `yaml:"provides"`
	}
	mraw, _ := os.ReadFile(filepath.Join(dir, "pack.yaml"))
	if err := yaml.Unmarshal(mraw, &m); err != nil {
		t.Fatal(err)
	}
	if m.Name != "demo.e1" || m.Version != "1.2.3" || m.APIVersion != 1 ||
		len(m.Provides.Experts) != 1 || m.Provides.Experts[0] != "imports/e1" ||
		len(m.Provides.Skills) != 1 || m.Provides.Skills[0] != "e1-skill" {
		t.Fatalf("合成 pack.yaml 不符: %+v", m)
	}
	// provenance 血缘
	var prov struct {
		DerivedFrom struct {
			Pack    string `json:"pack"`
			Version string `json:"version"`
			Expert  string `json:"expert"`
		} `json:"derived_from"`
		BaseURL string `json:"base_url"`
	}
	praw, _ := os.ReadFile(filepath.Join(dir, "provenance.json"))
	if err := json.Unmarshal(praw, &prov); err != nil {
		t.Fatal(err)
	}
	if prov.DerivedFrom.Pack != "demo" || prov.DerivedFrom.Version != "1.2.3" ||
		prov.DerivedFrom.Expert != "e1" || prov.BaseURL != "https://github.com/yi-nology/bianque-hub" {
		t.Fatalf("provenance 不符: %+v", prov)
	}
}

func TestDeriveExpertPackStubNoOptionalAssets(t *testing.T) {
	root := t.TempDir()
	packDir := writeExpertPack(t, root, "demo")
	dir, name, cleanup, err := deriveExpertPack(packDir, "e2", "")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if name != "demo.e2" {
		t.Fatalf("应 demo.e2: %s", name)
	}
	// e2 无技能/无 mcp 授权：skills、changes、mcp 不得有目录壳
	for _, rel := range []string{"skills", "changes", "mcp"} {
		if _, err := os.Stat(filepath.Join(dir, rel)); err == nil {
			t.Fatalf("e2 不应产生 %s/", rel)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "analyzers.yaml")); err != nil {
		t.Fatal("e2 的 analyzers 条目应携带")
	}
}

func TestDeriveExpertPackErrors(t *testing.T) {
	root := t.TempDir()
	packDir := writeExpertPack(t, root, "demo")
	// 未知专家（err 分支 cleanup 恒为 nil——boom 已自清临时目录）
	if _, _, cleanup, err := deriveExpertPack(packDir, "ghost", ""); err == nil {
		t.Fatal("未知专家应报错")
	} else if cleanup != nil {
		cleanup()
	}
	// 跨包技能引用不可携带
	p3 := filepath.Join(packDir, "e3")
	if err := os.MkdirAll(p3, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p3, "agent.yaml"), []byte("slug: imports/e3\nname: E3\nkind: stub\nroute_priority: P3\nskills:\n  - not-in-pack\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, cleanup, err := deriveExpertPack(packDir, "e3", "")
	if err == nil || !strings.Contains(err.Error(), "not-in-pack") {
		t.Fatalf("跨包技能引用应报错: %v", err)
	}
	if cleanup != nil {
		cleanup()
	}
	// provides_changes 引用缺位不可携带
	if err := os.MkdirAll(filepath.Join(packDir, "e4"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(packDir, "skills", "lonely-skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "skills", "lonely-skill", "SKILL.md"), []byte("---\nname: lonely-skill\ndescription: d\nversion: 0.1.0\nprovides_changes:\n  - ghost-change\n---\n正文"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "e4", "agent.yaml"), []byte("slug: imports/e4\nname: E4\nkind: stub\nroute_priority: P3\nskills:\n  - lonely-skill\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, cleanup, err = deriveExpertPack(packDir, "e4", "")
	if err == nil || !strings.Contains(err.Error(), "ghost-change") {
		t.Fatalf("缺位变更块引用应报错: %v", err)
	}
	if cleanup != nil {
		cleanup()
	}
}
