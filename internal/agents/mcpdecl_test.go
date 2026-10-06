// 包声明 MCP server 测试（批次五十三）：definition 段解析、_shared 基线被包覆盖、
// 包间字典序首见生效、纯契约清单不产生声明、conf 覆盖激活语义。
package agents

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

func mcpDeclFS(files map[string]string) fstest.MapFS {
	fs := packFS()
	for name, content := range files {
		fs[name] = mf(content)
	}
	return fs
}

func TestLoadMCPDeclsBasic(t *testing.T) {
	fs := mcpDeclFS(map[string]string{
		"k8s/mcp/k8sgpt.yaml": "name: k8sgpt\nversion: 1.0.0\ndefinition:\n  url: http://127.0.0.1:8085/mcp\n  timeout: 2m\n  selfcheck: false\ntools:\n  - {name: analyze, desc: 分析}\n",
		// 纯契约清单（无 definition）：不得产生声明。
		"os-basics/mcp/security-assistant.yaml": "name: security-assistant\nversion: 1.0.0\ntools:\n  - {name: grep_file, desc: 检索}\n",
	})
	out, err := LoadExperts(fs, 5)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(out.MCPDecls) != 1 {
		t.Fatalf("应恰有 1 条声明（纯契约不计）: %+v", out.MCPDecls)
	}
	d := out.MCPDecls["k8sgpt"]
	if d.Pack != "k8s" || d.Def.URL != "http://127.0.0.1:8085/mcp" || d.Def.DoSelfcheck() {
		t.Fatalf("声明解析错误: %+v", d)
	}
	if d.Enabled {
		t.Fatal("definition 缺 enabled 应缺省不激活")
	}
}

func TestLoadMCPDeclsConflictAndBaseline(t *testing.T) {
	fs := mcpDeclFS(map[string]string{
		// 包间同名：k8s < os-basics 字典序，k8s 首见生效，os-basics 警告让位。
		"os-basics/mcp/dup.yaml": "definition:\n  command: [\"second\"]\n",
		"k8s/mcp/dup.yaml":       "definition:\n  command: [\"first\"]\n",
		// _shared 基线：不覆盖包；缺包场景可见。
		"_shared/mcp/base.yaml": "definition:\n  command: [\"base\"]\n",
	})
	out, err := LoadExperts(fs, 5)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := out.MCPDecls["dup"]; got.Pack != "k8s" || got.Def.Command[0] != "first" {
		t.Fatalf("包间冲突应字典序首见生效: %+v", got)
	}
	if got := out.MCPDecls["base"]; got.Pack != "_shared" {
		t.Fatalf("_shared 基线应生效: %+v", got)
	}
	found := false
	for _, w := range out.Warnings() {
		if strings.Contains(w, "MCP 声明跨包重复") && strings.Contains(w, "dup") {
			found = true
		}
	}
	if !found {
		t.Fatalf("包间冲突缺警告: %v", out.Warnings())
	}
}

func TestEffectiveMCPServers(t *testing.T) {
	tr := true
	decls := map[string]MCPDecl{
		"oo-github": {Server: "oo-github", Pack: "oo-devops",
			Def: conf.MCPServer{Command: []string{"oo", "github"}}},
	}
	// conf 同名覆盖包声明（站点激活=conf 显式条目）；其余 conf 原样。
	servers := map[string]conf.MCPServer{
		"ask-ops":   {Command: []string{"tools", "ask-ops"}},
		"oo-github": {Command: []string{"site", "github"}, Enabled: &tr},
	}
	eff := EffectiveMCPServers(servers, decls)
	if len(eff) != 2 {
		t.Fatalf("应 2 条: %+v", eff)
	}
	if got := eff["ask-ops"]; got.FromPack != "" || !got.IsEnabled() {
		t.Fatalf("conf 原生条目不变: %+v", got)
	}
	if got := eff["oo-github"]; got.FromPack != "" || got.Command[0] != "site" {
		t.Fatalf("conf 应覆盖包声明且无 FromPack: %+v", got)
	}
	// 无 conf 覆盖的包声明：合并视图里缺省硬关 + FromPack 溯源。
	eff2 := EffectiveMCPServers(map[string]conf.MCPServer{}, decls)
	got := eff2["oo-github"]
	if got.IsEnabled() {
		t.Fatal("包声明合并后应缺省硬关")
	}
	if got.FromPack != "oo-devops" {
		t.Fatalf("应带 FromPack 溯源: %q", got.FromPack)
	}
	if got.Enabled == nil || *got.Enabled {
		t.Fatal("Enabled 应为显式 false 指针（硬关而非缺省开）")
	}
}

// definition 内容合法性 fail-fast（批次五十三续）：command/url 互斥、都空、
// url 带凭证引用——坏定义死在加载期（pack-lint/reload）而不是装包后进程启动。
func TestLoadMCPDeclsInvalidDefinition(t *testing.T) {
	cases := map[string]string{
		"都配":    "definition:\n  command: [x]\n  url: http://x/mcp\n",
		"都空":    "definition: {}\n",
		"url凭证": "definition:\n  url: http://x/mcp\n  credentials: [ssh:*]\n",
	}
	for name, defYAML := range cases {
		t.Run(name, func(t *testing.T) {
			fs := mcpDeclFS(map[string]string{"k8s/mcp/broken.yaml": defYAML})
			_, err := LoadExperts(fs, 5)
			if err == nil {
				t.Fatalf("%s: 应失败", name)
			}
			if !strings.Contains(err.Error(), "definition") {
				t.Fatalf("错误应指向 definition: %v", err)
			}
		})
	}
}

// ── 治理覆盖解析（批次一百八十七：激活位+凭证绑定 DB 覆盖层）──

func TestApplyMCPOverlay(t *testing.T) {
	on, off := true, false
	base := map[string]conf.MCPServer{
		// 包声明条目：EffectiveMCPServers 产出的形态（Enabled 强制 false + FromPack 溯源）
		"gitlab-ops": {Command: []string{"tools"}, Enabled: &off, FromPack: "gitlab-ops", Credentials: []string{"gitlab:*"}},
		// conf 原生条目：激活归 conf，覆盖位必须被忽略
		"sysprobe": {Command: []string{"tools"}, Enabled: &on},
	}
	overlay := map[string]McpOverlay{
		"gitlab-ops": {PackActivated: true, CredsOverride: []string{"gitlab:prod"}},
		"sysprobe":   {PackActivated: true},  // conf 原生：不得翻转
		"not-exist":  {PackActivated: true},  // 未知 server：无操作
	}
	got := ApplyMCPOverlay(base, overlay)
	if !got["gitlab-ops"].IsEnabled() {
		t.Fatal("包声明条目 PackActivated 应翻 Enabled")
	}
	if got["gitlab-ops"].FromPack != "gitlab-ops" {
		t.Fatal("激活后 FromPack 溯源必须保留")
	}
	if !slices.Equal(got["gitlab-ops"].Credentials, []string{"gitlab:prod"}) {
		t.Fatalf("绑定覆盖未生效: %v", got["gitlab-ops"].Credentials)
	}
	if !got["sysprobe"].IsEnabled() || got["sysprobe"].FromPack != "" {
		t.Fatal("conf 原生条目不受覆盖位影响")
	}
	// 关激活：Enabled 回 false（硬关语义与装包缺省一致）
	overlay["gitlab-ops"] = McpOverlay{PackActivated: false}
	if ApplyMCPOverlay(base, overlay)["gitlab-ops"].IsEnabled() {
		t.Fatal("关激活应回到硬关")
	}
	// CredsOverride nil=不覆盖：定义内引用原样保留
	overlay["gitlab-ops"] = McpOverlay{PackActivated: true}
	if !slices.Equal(ApplyMCPOverlay(base, overlay)["gitlab-ops"].Credentials, []string{"gitlab:*"}) {
		t.Fatal("nil 覆盖应跟随定义")
	}
}

func TestStripUndeclaredRefs(t *testing.T) {
	servers := map[string]conf.MCPServer{
		"a": {Credentials: []string{"gitlab:*", "ghost:x"}},
		"b": {Credentials: []string{"ghost:*"}},
	}
	soft := map[string]bool{"a": true} // 仅 a 是 DB 覆盖来源（软化），b 保持 fail-fast 语义由调用方处理
	stripped := StripUndeclaredRefs(servers, soft, func(typ string) bool { return typ == "gitlab" })
	if !slices.Equal(servers["a"].Credentials, []string{"gitlab:*"}) {
		t.Fatalf("未声明类型引用应被剔除: %v", servers["a"].Credentials)
	}
	if len(stripped) != 1 || !strings.Contains(stripped[0], "a") || !strings.Contains(stripped[0], "ghost:x") {
		t.Fatalf("剔除明细缺失: %v", stripped)
	}
	if !slices.Equal(servers["b"].Credentials, []string{"ghost:*"}) {
		t.Fatal("非 soft server 不得动")
	}
	// 零 soft 集：恒等操作
	zero := StripUndeclaredRefs(servers, nil, func(string) bool { return false })
	if len(zero) != 0 {
		t.Fatalf("空 soft 集不应剔除任何引用: %v", zero)
	}
}
