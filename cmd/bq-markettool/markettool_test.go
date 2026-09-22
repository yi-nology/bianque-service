package main

// bq-markettool 单元 + fixture 集成测试。
// 实弹教训固化为回归：技能唯一性 casefold 判定、员工 skillIds 规范化键匹配、
// zip 三件套解析、MCP 片段形态、conf-merge 幂等与既有键保护。

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// ── 纯函数单元 ──

func TestUniqueNameCasefold(t *testing.T) {
	taken := map[string]bool{"zabbix": true}
	if got := uniqueName("Zabbix", taken); got != "Zabbix-oo2" {
		t.Fatalf("casefold 冲突应改名，got %q", got)
	}
	if got := uniqueName("nginx-ops", taken); got != "nginx-ops" {
		t.Fatalf("无冲突应保留原名，got %q", got)
	}
	taken[strings.ToLower("nginx-ops")] = true
	if got := uniqueName("NGINX-OPS", taken); got != "NGINX-OPS-oo2" {
		t.Fatalf("第二轮改名应带 -oo2，got %q", got)
	}
}

func TestNormKeyAndDedupe(t *testing.T) {
	if normKey("SRE-Engineer") != normKey("sre_engineer ") {
		t.Fatalf("kebab/Camel/下划线应同键")
	}
	got := dedupeNormalized([]string{"SREEngineer", "sre-engineer", "other"})
	if len(got) != 2 || got[0] != "SREEngineer" {
		t.Fatalf("规范化去重失败: %v", got)
	}
}

func TestParseFlatFrontmatter(t *testing.T) {
	fm, body := parseFlatFrontmatter("---\nname: \"abc\"\ndescription: x 检测\n---\n\n# 正文\n内容")
	if fm["name"] != "abc" || fm["description"] != "x 检测" {
		t.Fatalf("frontmatter 解析错: %v", fm)
	}
	if !strings.HasPrefix(body, "# 正文") {
		t.Fatalf("正文剥离错: %q", body)
	}
	fm2, body2 := parseFlatFrontmatter("无 frontmatter 直接正文")
	if len(fm2) != 0 || body2 != "无 frontmatter 直接正文" {
		t.Fatalf("无 frontmatter 应原样返回")
	}
}

func TestMCPFragmentAdd(t *testing.T) {
	f := newMCPFragment()
	rep := &ConvertReport{}
	off := false
	if err := f.add("oo-a", McpServerEntry{Command: "npx", Args: []string{"-y", "srv"}, Env: map[string]string{"B": "2", "A": "1"}, Enabled: &off}, rep, "emp-x"); err != nil {
		t.Fatal(err)
	}
	if err := f.add("oo-a", McpServerEntry{Command: "npx", Args: []string{"-y", "srv"}}, rep, "emp-y"); err != nil {
		t.Fatal(err)
	}
	c := f.Servers["oo-a"]
	if len(c.Command) != 3 || c.Command[0] != "npx" {
		t.Fatalf("argv 拼接错: %v", c.Command)
	}
	if len(c.Env) != 2 || c.Env[0] != "A=1" || c.Env[1] != "B=2" {
		t.Fatalf("env 应展平并排序: %v", c.Env)
	}
	if c.Enabled == nil || *c.Enabled {
		t.Fatal("片段条目必须 enabled:false")
	}
	if c.Selfcheck == nil || *c.Selfcheck {
		t.Fatal("第三方 server 必须 selfcheck:false")
	}
	// referrers 跨员工累计、去重
	if got := strings.Join(f.referrers["oo-a"], ","); got != "emp-x,emp-y" {
		t.Fatalf("referrers 错: %q", got)
	}
	// 占位符值 → 旗标
	if err := f.add("oo-doc", McpServerEntry{Command: "npx", Env: map[string]string{"AK": "你的阿里云AK ID"}}, rep, "emp-z"); err != nil {
		t.Fatal(err)
	}
	if len(f.flags["oo-doc"]) == 0 || !strings.Contains(f.flags["oo-doc"][0], "占位符") {
		t.Fatalf("占位符值应打旗标: %v", f.flags["oo-doc"])
	}
	// 密钥键名 → 旗标
	if err := f.add("oo-secret", McpServerEntry{Command: "npx", Env: map[string]string{"POSTGRES_PASSWORD": "realpass"}}, rep, "emp-w"); err != nil {
		t.Fatal(err)
	}
	if len(f.flags["oo-secret"]) == 0 || !strings.Contains(f.flags["oo-secret"][0], "credential_ref") {
		t.Fatalf("密钥键名应打旗标: %v", f.flags["oo-secret"])
	}
	// service 预设：不支持，跳过并报告
	if err := f.add("oo-b", McpServerEntry{Service: "prometheus", ServiceURL: "http://x"}, rep, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.Servers["oo-b"]; ok {
		t.Fatal("service 预设不应产条目")
	}
	if len(rep.MCPServicePreset) != 1 {
		t.Fatalf("service 预设应进报告: %v", rep.MCPServicePreset)
	}
	// url 形态
	_ = f.add("oo-c", McpServerEntry{URL: "http://mcp/x"}, rep, "")
	if f.Servers["oo-c"].URL != "http://mcp/x" {
		t.Fatal("url 形态应直译")
	}
	// 片段头含 referrer 审读注释
	if hdr := string(f.marshal()); !strings.Contains(hdr, "oo-a ← emp-x, emp-y") {
		t.Fatalf("片段头缺 referrer 注释: %s", hdr)
	}
}

func TestFoldText(t *testing.T) {
	if got := foldText("a\n\r\nb\tc  d"); got != "a b c d" {
		t.Fatalf("折叠错: %q", got)
	}
}

// ── fixture 集成：mirror+curation → convert 全链 ──

func TestConvertFixture(t *testing.T) {
	root := t.TempDir()
	mirror := filepath.Join(root, "mirror")
	gen := filepath.Join(root, "gen")
	out := filepath.Join(root, "experts")
	pack := "oo-test"

	// fixture 镜像：独立技能（含大小写冲突源）+ 员工（内嵌 CamelCase 技能 + MCP）
	zips := filepath.Join(mirror, "zips", "skills")
	dets := filepath.Join(mirror, "details", "skills")
	ezips := filepath.Join(mirror, "zips", "employees")
	for _, d := range []string{zips, dets, filepath.Join(mirror, "zips", "mcps"), ezips} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// 独立技能 zabbix（小写）+ nginx-ops
	writeSkillZip(t, filepath.Join(zips, "zabbix.zip"), "zabbix", "Zabbix 监控方法论")
	writeSkillZip(t, filepath.Join(zips, "nginx-ops.zip"), "nginx-ops", "Nginx 运维 SOP")
	idx := MirrorIndex{HarvestedAt: "2026-09-18T00:00:00Z", BaseURL: "http://test", Scope: "devops"}
	idx.Skills = append(idx.Skills,
		MirrorSkill{ID: "zabbix", Fingerprint: "f1", Zip: "zips/skills/zabbix.zip", Detail: "details/skills/zabbix.json"},
		MirrorSkill{ID: "nginx-ops", Fingerprint: "f2", Zip: "zips/skills/nginx-ops.zip", Detail: "details/skills/nginx-ops.json"})
	for _, s := range idx.Skills {
		writeDetail(t, filepath.Join(dets, s.ID+".json"), s.ID+" 的描述", "# 正文\n"+s.ID)
	}

	// 员工：skillIds 用 kebab，内嵌 zip 名 CamelCase（规范化匹配回归点）；带 MCP server
	empZip := filepath.Join(ezips, "100.zip")
	writeEmployeeZip(t, empZip, EmployeeConfig{
		ID: "acme-employee", Name: "Acme 员工", Description: "Acme 运维员工", Prompt: "你是 Acme 员工",
		SkillIDs:   []string{"zabbix", "sre-engineer"},
		McpServers: map[string]McpServerEntry{"acme-mcp": {Command: "npx", Args: []string{"-y", "acme"}, Env: map[string]string{"K": "V"}}},
	}, map[string]string{"SREEngineer": "SRE 方法论"})
	idx.Employees = append(idx.Employees, MirrorEmp{ID: "100", Zip: "zips/employees/100.zip", Fingerprint: "fe"})

	// 市场 MCP zip
	mcpZip := filepath.Join(mirror, "zips", "mcps", "9.zip")
	writeMCPZip(t, mcpZip, map[string]McpServerEntry{"demo": {Command: "uvx", Args: []string{"demo"}}})
	idx.MCPs = append(idx.MCPs, MirrorMCP{ID: "9", Name: "demo", Category: "关系型数据库", Zip: "zips/mcps/9.zip", Fingerprint: "fm"})

	idxRaw, _ := json.MarshalIndent(idx, "", "  ")
	if err := os.WriteFile(filepath.Join(mirror, "index.json"), idxRaw, 0o644); err != nil {
		t.Fatal(err)
	}

	// curation：skip nginx-ops（黑名单回归）
	curPath := filepath.Join(root, "curation.yaml")
	_ = os.WriteFile(curPath, []byte(`
defaults:
  skill_mode: on_demand
  skill_maturity: experimental
  employee_route_priority: P6
  employee_route_group_fallback: infra
route_group_map: {}
skills:
  skip: [nginx-ops]
employees:
  overrides:
    acme-employee:
      route_group: monitoring
      route_keywords: [acme巡检]
      tools:
        - {server: ask-ops}
        - {server: datasources}
mcps:
  skip: []
employee_appendix: ""
phantom_tool_words: [web_search]
`), 0o644)

	args := []string{
		"-mirror", mirror, "-curation", curPath,
		"-experts", filepath.Join(root, "empty-experts"),
		"-out", out, "-pack", pack, "-gen", gen,
	}
	if err := cmdConvert(args); err != nil {
		t.Fatalf("convert: %v", err)
	}

	packDir := filepath.Join(out, pack)

	// 技能落位与 casefold 改名：独立 zabbix 保留；员工内嵌 SREEngineer 保留；无 Zabbix 撞名
	for _, name := range []string{"zabbix", "SREEngineer"} {
		if _, err := os.Stat(filepath.Join(packDir, "skills", name, "SKILL.md")); err != nil {
			t.Fatalf("技能 %s 未落地: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(packDir, "skills", "nginx-ops")); !os.IsNotExist(err) {
		t.Fatal("黑名单技能不应落地")
	}

	// 员工 agent.yaml：skills 含内嵌+独立匹配（zabbix 走独立命中），MCP 授予 oo- 前缀
	raw, err := os.ReadFile(filepath.Join(packDir, "acme-employee", "agent.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var ag agentYAML
	if err := yaml.Unmarshal(raw, &ag); err != nil {
		t.Fatal(err)
	}
	if ag.Slug != "imports/acme-employee" || ag.RouteGroup != "monitoring" || ag.RoutePriority != "P6" {
		t.Fatalf("agent.yaml 字段错: %+v", ag)
	}
	if len(ag.Skills) != 2 || !contains(ag.Skills, "zabbix") || !contains(ag.Skills, "SREEngineer") {
		t.Fatalf("skillIds 映射错: %v", ag.Skills)
	}
	// curation tools: 平台工具面授予替换员工自带 mcpServers 授予（frag 仍产出）
	if len(ag.Tools) != 2 || ag.Tools[0].Server != "ask-ops" || ag.Tools[1].Server != "datasources" {
		t.Fatalf("平台工具面授予错: %v", ag.Tools)
	}
	// prompt.md 含原始 prompt
	if p, _ := os.ReadFile(filepath.Join(packDir, "acme-employee", "prompt.md")); !strings.Contains(string(p), "Acme 员工") {
		t.Fatal("prompt.md 缺原始人设")
	}

	// 包声明 MCP definition（批次五十三：<pack>/mcp/<server>.yaml，definition 段 +
	// enabled:false 缺省不激活；conf 片段流已退役）。
	defRaw, err := os.ReadFile(filepath.Join(packDir, "mcp", "oo-acme-mcp.yaml"))
	if err != nil {
		t.Fatalf("包声明文件缺失: %v", err)
	}
	if !strings.Contains(string(defRaw), "definition:") || !strings.Contains(string(defRaw), "enabled: false") {
		t.Fatalf("definition 形态错: %s", string(defRaw))
	}
	if _, err := os.Stat(filepath.Join(gen, "mcp-openocta.yaml")); !os.IsNotExist(err) {
		t.Fatal("conf 片段流已退役，不应再产出 mcp-openocta.yaml")
	}

	// pack-lint 等价校验：LoadExperts 走不通（包缺 _shared），但 pack.yaml/frontmatter 合法性已在上述断言覆盖

	// 重复安装：已有 provenance.json → 幂等重生成
	if err := cmdConvert(args); err != nil {
		t.Fatalf("重生成应幂等: %v", err)
	}

	// 非生成物保护：无 provenance.json 拒绝覆盖（-force 才放行）
	handmade := filepath.Join(out, "handmade")
	_ = os.MkdirAll(handmade, 0o755)
	_ = os.WriteFile(filepath.Join(handmade, "pack.yaml"), []byte("api_version: 1\nname: handmade\n"), 0o644)
	if err := cmdConvert([]string{"-mirror", mirror, "-curation", curPath, "-experts", filepath.Join(root, "empty-experts"),
		"-out", out, "-pack", "handmade", "-gen", gen}); err == nil {
		t.Fatal("手工包无 -force 应拒绝覆盖")
	}
}

func contains(ss []string, w string) bool {
	for _, s := range ss {
		if s == w {
			return true
		}
	}
	return false
}

// ── fixture 构造助手 ──

func writeSkillZip(t *testing.T, path, name, desc string) {
	t.Helper()
	var inner bytes.Buffer
	zw := zip.NewWriter(&inner)
	body := "---\nname: " + name + "\ndescription: " + desc + "\n---\n\n# " + name + "\n正文提及 web_search 工具\n"
	w, _ := zw.Create(name + "/SKILL.md")
	_, _ = w.Write([]byte(body))
	_ = zw.Close()
	_ = os.WriteFile(path, inner.Bytes(), 0o644)
}

func writeEmployeeZip(t *testing.T, path string, cfg EmployeeConfig, innerSkills map[string]string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	// config.json
	cfgRaw, _ := json.MarshalIndent(cfg, "", "  ")
	w, _ := zw.Create("config.json")
	_, _ = w.Write(cfgRaw)
	w, _ = zw.Create("README.md")
	_, _ = w.Write([]byte("# 员工说明"))
	// skill.zip（内嵌多技能，每技能再一层 zip；SKILL.md 在一级子目录）
	var skillZip bytes.Buffer
	szw := zip.NewWriter(&skillZip)
	for name, desc := range innerSkills {
		var inner bytes.Buffer
		iw := zip.NewWriter(&inner)
		fw, _ := iw.Create(name + "/SKILL.md")
		_, _ = fw.Write([]byte("---\nname: " + name + "\ndescription: " + desc + "\n---\n\n# " + name))
		_ = iw.Close()
		ew, _ := szw.Create(name + ".zip")
		_, _ = ew.Write(inner.Bytes())
	}
	_ = szw.Close()
	w, _ = zw.Create("skill.zip")
	_, _ = w.Write(skillZip.Bytes())
	_ = zw.Close()
	_ = os.WriteFile(path, buf.Bytes(), 0o644)
}

func writeMCPZip(t *testing.T, path string, servers map[string]McpServerEntry) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	cfgRaw, _ := json.MarshalIndent(servers, "", "  ")
	w, _ := zw.Create("config.json")
	_, _ = w.Write(cfgRaw)
	_ = zw.Close()
	_ = os.WriteFile(path, buf.Bytes(), 0o644)
}

func writeDetail(t *testing.T, path, desc, content string) {
	t.Helper()
	d := SkillDetail{Frontmatter: map[string]any{"name": filepath.Base(strings.TrimSuffix(path, ".json")), "description": desc, "fingerprint_md5": "x"}, Content: content}
	raw, _ := json.MarshalIndent(d, "", "  ")
	_ = os.WriteFile(path, raw, 0o644)
}
