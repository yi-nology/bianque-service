package agents

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestLoadPackKnowledge(t *testing.T) {
	fsys := fstest.MapFS{
		"p/knowledge/manifest.yaml": mf("api_version: 1\npack: p\ndocs:\n  - path: a.md\n    layer: upstream\n  - path: sub/b.md\n"),
		"p/knowledge/a.md":          mf("---\ntitle: A\ntags: [x, y]\nlayer: upstream\nscope: global\n---\nbody\n"),
		"p/knowledge/sub/b.md":      mf("---\ntitle: B\nlayer: bianque\n---\nbody\n"),
	}
	docs, err := loadPackKnowledge(fsys, "p")
	if err != nil {
		t.Fatalf("loadPackKnowledge: %v", err)
	}
	if len(docs) != 2 {
		t.Fatalf("docs=%d", len(docs))
	}
	if docs[0].Path != "a.md" || docs[0].Title != "A" || docs[0].Layer != "upstream" || docs[0].Scope != "global" {
		t.Fatalf("doc0=%+v", docs[0])
	}
	if docs[0].Hash == "" {
		t.Fatal("hash 为空")
	}
	if docs[1].Layer != "bianque" || docs[1].Scope != "global" {
		t.Fatalf("doc1=%+v", docs[1])
	}
}

func TestLoadPackKnowledgeRejectsMissingManifest(t *testing.T) {
	fsys := fstest.MapFS{"p/knowledge/a.md": mf("---\ntitle: A\n---\n")}
	if _, err := loadPackKnowledge(fsys, "p"); err == nil || !strings.Contains(err.Error(), "manifest.yaml") {
		t.Fatalf("err=%v", err)
	}
}

func TestLoadPackKnowledgeRejectsInvalidScope(t *testing.T) {
	fsys := fstest.MapFS{
		"p/knowledge/manifest.yaml": mf("api_version: 1\ndocs:\n  - path: a.md\n"),
		"p/knowledge/a.md":          mf("---\ntitle: A\nlayer: bianque\nscope: team\n---\n"),
	}
	if _, err := loadPackKnowledge(fsys, "p"); err == nil || !strings.Contains(err.Error(), "scope") {
		t.Fatalf("err=%v", err)
	}
}

func TestLoadPackRenderRules(t *testing.T) {
	fsys := fstest.MapFS{
		"p/render/charts.yaml": mf(`api_version: 1
rules:
  - id: metrics
    match: {tool: query_metrics}
    foreach: "$.results[*].charts[*]"
    chart:
      type: line
      title: "$.title"
      unit: "$.unit"
      series: "$.series"
      pointFormat: unix_ms
  - id: anomalies
    match: {tool: find_anomalies}
    foreach: "$.anomalies[*]"
    chart:
      type: bar
      title: "异常"
      unit: "$.unit"
      items:
        - {label: "$.subject", value: "$.deviation"}
`),
	}
	rules, err := loadPackRenderRules(fsys, "p")
	if err != nil {
		t.Fatalf("loadPackRenderRules: %v", err)
	}
	if len(rules) != 2 || rules[0].ID != "metrics" || rules[1].Chart.Type != "bar" {
		t.Fatalf("rules=%+v", rules)
	}
}

func TestLoadPackRenderRulesRejectsBadPath(t *testing.T) {
	fsys := fstest.MapFS{
		"p/render/charts.yaml": mf(`api_version: 1
rules:
  - id: bad
    match: {tool: t}
    chart: {type: line, title: "$.a[?(@.x)]", series: "$.s"}
`),
	}
	if _, err := loadPackRenderRules(fsys, "p"); err == nil || !strings.Contains(err.Error(), "路径非法") {
		t.Fatalf("err=%v", err)
	}
}

func TestLoadExpertsLoadsAssets(t *testing.T) {
	fsys := packFS()
	fsys["os-basics/knowledge/manifest.yaml"] = mf("api_version: 1\ndocs:\n  - path: a.md\n    layer: upstream\n")
	fsys["os-basics/knowledge/a.md"] = mf("---\ntitle: A\n---\nbody\n")
	fsys["os-basics/render/charts.yaml"] = mf("api_version: 1\nrules:\n  - id: r\n    match: {tool: t}\n    chart: {type: bar, title: \"X\", items: [{label: \"a\", value: \"1\"}]}\n")
	out, err := LoadExperts(fsys, 5)
	if err != nil {
		t.Fatalf("LoadExperts: %v", err)
	}
	if len(out.Knowledge["os-basics"]) != 1 {
		t.Fatalf("knowledge=%+v", out.Knowledge)
	}
	if len(out.RenderRules["os-basics"]) != 1 {
		t.Fatalf("render=%+v", out.RenderRules)
	}
	var found bool
	for _, meta := range out.Metas {
		if meta.Name == "os-basics" {
			found = meta.KnowledgeDocs == 1 && meta.RenderRules == 1
		}
	}
	if !found {
		t.Fatalf("meta 计数未回填: %+v", out.Metas)
	}
}

func TestLoadExpertsRejectsWriteToolGrant(t *testing.T) {
	fsys := packFS()
	fsys["os-basics/mcp/kylin.yaml"] = mf("name: kylin\nwrite_tools: [danger]\ndefinition:\n  url: http://127.0.0.1:1/mcp\n")
	fsys["os-basics/disk/agent.yaml"] = mf("slug: specialists/disk\nname: 磁盘\nlayer: expert\nkind: stub\npluggable: false\nroute_priority: P6\nroute_group: storage\nsymptoms: [磁盘满]\ntools: [{server: kylin, allow: [danger]}]\n")
	_, err := LoadExperts(fsys, 5)
	if err == nil || !strings.Contains(err.Error(), "写工具") {
		t.Fatalf("err=%v", err)
	}
}

func TestLoadMCPDeclsWriteTools(t *testing.T) {
	fsys := fstest.MapFS{
		"p/mcp/kylin.yaml": mf("name: kylin\nwrite_tools: [danger, danger, \"\"]\ndefinition:\n  url: http://127.0.0.1:1/mcp\n"),
	}
	decls, _, err := LoadMCPDecls(fsys)
	if err != nil {
		t.Fatalf("LoadMCPDecls: %v", err)
	}
	got := decls["kylin"].WriteTools
	if len(got) != 1 || got[0] != "danger" {
		t.Fatalf("write_tools=%v", got)
	}
}
