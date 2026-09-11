package skills

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	akskill "git.enjoye.top/enjoydream/agentkit/skill"
)

func skillRef(name string) akskill.Ref { return akskill.Ref{Name: name, Source: "file"} }

// mf 构造 MapFS 文件项。
func mf(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }

func skillFS() fstest.MapFS {
	return fstest.MapFS{
		"_shared/skills/sop/SKILL.md":          mf("---\nname: SOP\ndescription: 通用诊断流程\n---\n\n流程正文"),
		"os-basics/skills/net-detect/SKILL.md": mf("---\nname: 网络检测\ndescription: 网络攻击检测方法\nmode: on_demand\nversion: 1.2.0\nmaturity: stable\nrequires_mcp:\n  - server: ask-ops\n    tools: [get_logs]\n---\n\n检测方法论正文"),
	}
}

// TestModeParse 默认 static；on_demand 识别；mode 非法 fail-fast。
func TestModeParse(t *testing.T) {
	lib, err := LoadFromFS(skillFS())
	if err != nil {
		t.Fatal(err)
	}
	if m := lib.Describe("sop"); m.Mode != ModeStatic {
		t.Fatalf("缺省 mode 应为 static: %+v", m)
	}
	if m := lib.Describe("net-detect"); m.Mode != ModeOnDemand || m.Description != "网络攻击检测方法" {
		t.Fatalf("on_demand 解析异常: %+v", m)
	}
	bad := fstest.MapFS{"p/skills/s1/SKILL.md": mf("---\nname: x\nmode: magic\n---\n正文")}
	if _, err := LoadFromFS(bad); err == nil {
		t.Fatal("非法 mode 未拦截")
	}
}

// TestMaturityDefaults _shared 缺省 frozen；包内缺省 experimental；显式值保留。
func TestMaturityDefaults(t *testing.T) {
	lib, err := LoadFromFS(skillFS())
	if err != nil {
		t.Fatal(err)
	}
	if m := lib.Describe("sop"); m.Maturity != MaturityFrozen {
		t.Fatalf("_shared 缺省应为 frozen: %+v", m)
	}
	if m := lib.Describe("net-detect"); m.Maturity != MaturityStable || m.Version != "1.2.0" {
		t.Fatalf("显式 maturity/version 未生效: %+v", m)
	}
	packDefault := fstest.MapFS{"os-basics/skills/s1/SKILL.md": mf("---\nname: s1\n---\n正文")}
	lib2, err := LoadFromFS(packDefault)
	if err != nil {
		t.Fatal(err)
	}
	if m := lib2.Describe("s1"); m.Maturity != MaturityExperimental || m.Version != DefaultVersion {
		t.Fatalf("包内缺省应为 experimental/0.0.0: %+v", m)
	}
}

// TestRequiresMCPYAML 嵌套 requires_mcp 解析。
func TestRequiresMCPYAML(t *testing.T) {
	lib, err := LoadFromFS(skillFS())
	if err != nil {
		t.Fatal(err)
	}
	m := lib.Describe("net-detect")
	if len(m.RequiresMCP) != 1 || m.RequiresMCP[0].Server != "ask-ops" ||
		len(m.RequiresMCP[0].Tools) != 1 || m.RequiresMCP[0].Tools[0] != "get_logs" {
		t.Fatalf("requires_mcp 解析异常: %+v", m.RequiresMCP)
	}
}

// TestDeprecatedWindow 缺 remove_after 失败；非法日期失败；过期判定。
func TestDeprecatedWindow(t *testing.T) {
	bad := fstest.MapFS{"p/skills/s1/SKILL.md": mf("---\nname: s1\nmaturity: deprecated\n---\n正文")}
	if _, err := LoadFromFS(bad); err == nil || !strings.Contains(err.Error(), "remove_after") {
		t.Fatalf("deprecated 缺 remove_after 应失败: %v", err)
	}
	badDate := fstest.MapFS{"p/skills/s1/SKILL.md": mf("---\nname: s1\nmaturity: deprecated\ndeprecated:\n  remove_after: tomorrow\n---\n正文")}
	if _, err := LoadFromFS(badDate); err == nil {
		t.Fatal("非法 remove_after 应失败")
	}
	ok := fstest.MapFS{"p/skills/s1/SKILL.md": mf("---\nname: s1\nmaturity: deprecated\ndeprecated:\n  replaced_by: s2\n  remove_after: 2099-01-01\n---\n正文")}
	lib, err := LoadFromFS(ok)
	if err != nil {
		t.Fatal(err)
	}
	m := lib.Describe("s1")
	if m.DeprecationExpired(time.Now()) {
		t.Fatal("2099 窗口不应过期")
	}
	if len(lib.DeprecatedExpiredInUse(map[string][]string{"s1": {"a"}}, time.Now())) != 0 {
		t.Fatal("未过期不应进失败清单")
	}
	// 过期
	past := fstest.MapFS{"p/skills/s1/SKILL.md": mf("---\nname: s1\nmaturity: deprecated\ndeprecated:\n  remove_after: 2020-01-01\n---\n正文")}
	lib2, _ := LoadFromFS(past)
	if got := lib2.DeprecatedExpiredInUse(map[string][]string{"s1": {"a"}}, time.Now()); len(got) != 1 {
		t.Fatalf("过期且被引用应失败: %v", got)
	}
	if got := lib2.DeprecatedExpiredInUse(map[string][]string{}, time.Now()); len(got) != 0 {
		t.Fatalf("无引用不应失败: %v", got)
	}
}

// TestBadYAML 非法 frontmatter YAML fail-fast。
func TestBadYAML(t *testing.T) {
	bad := fstest.MapFS{"p/skills/s1/SKILL.md": mf("---\nname: [unclosed\n---\n正文")}
	if _, err := LoadFromFS(bad); err == nil {
		t.Fatal("非法 YAML 应失败")
	}
}

// TestRewriteMode 结构化 mode 写回保留嵌套字段与正文。
func TestRewriteMode(t *testing.T) {
	src := "---\nname: s1\ndescription: d\nmode: static\nversion: 1.0.0\nmaturity: stable\nrequires_mcp:\n    - server: ask-ops\n      tools:\n        - get_logs\n---\n\n正文段"
	out, err := RewriteMode(src, ModeOnDemand)
	if err != nil {
		t.Fatal(err)
	}
	lib := fstest.MapFS{"p/skills/s1/SKILL.md": mf(out)}
	l, err := LoadFromFS(lib)
	if err != nil {
		t.Fatal(err)
	}
	m := l.Describe("s1")
	if m.Mode != ModeOnDemand || m.Maturity != MaturityStable || m.Version != "1.0.0" {
		t.Fatalf("写回后元数据丢失: %+v", m)
	}
	if len(m.RequiresMCP) != 1 || m.RequiresMCP[0].Server != "ask-ops" {
		t.Fatalf("嵌套 requires_mcp 丢失: %+v", m.RequiresMCP)
	}
	body, _ := l.Body("s1")
	if body != "正文段" {
		t.Fatalf("正文被破坏: %q", body)
	}
	if _, err := RewriteMode("无围栏", ModeStatic); err == nil {
		t.Fatal("无 frontmatter 应报错")
	}
}

// TestRewriteBody 保留 frontmatter 原文，仅替换正文。
func TestRewriteBody(t *testing.T) {
	src := "---\nname: s1\nmode: static\n---\n\n旧正文"
	out, err := RewriteBody(src, "新正文")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "name: s1") || !strings.Contains(out, "新正文") || strings.Contains(out, "旧正文") {
		t.Fatalf("RewriteBody 异常: %q", out)
	}
}

// TestGetFullBodyStripped Get 返回全文（静态注入语义不变）；Body 剥离 frontmatter。
func TestGetFullBodyStripped(t *testing.T) {
	lib, _ := LoadFromFS(skillFS())
	full, _ := lib.Get("net-detect")
	if !strings.Contains(full, "mode: on_demand") || !strings.Contains(full, "检测方法论正文") {
		t.Fatal("Get 应返回全文")
	}
	body, _ := lib.Body("net-detect")
	if strings.Contains(body, "on_demand") || !strings.Contains(body, "检测方法论正文") {
		t.Fatalf("Body 应剥离 frontmatter: %q", body)
	}
}

// TestDecisionProvider 决策式加载：Resolve 剥离正文+校验存在；别名归一。
func TestDecisionProvider(t *testing.T) {
	lib, _ := LoadFromFS(skillFS())
	p := DecisionProvider{Lib: lib}
	sk, err := p.Resolve(context.Background(), skillRef("net-detect"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sk.Content, "frontmatter") || sk.Content != "检测方法论正文" {
		t.Fatalf("Resolve Content 异常: %q", sk.Content)
	}
	if sk.Checksum == "" {
		t.Fatal("checksum 缺失")
	}
	if _, err := p.Resolve(context.Background(), skillRef("不存在")); err == nil {
		t.Fatal("未知技能应报错")
	}
	if n, ok := p.CanonicalName("网络检测"); !ok || n != "net-detect" {
		t.Fatalf("别名归一失败: %q %v", n, ok)
	}
	metas, err := p.ListSkills(context.Background())
	if err != nil || len(metas) != 2 {
		t.Fatalf("ListSkills 异常: %v %v", metas, err)
	}
}
