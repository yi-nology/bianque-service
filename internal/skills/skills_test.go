package skills

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"

	akskill "git.enjoye.top/enjoydream/agentkit/skill"
)

func skillRef(name string) akskill.Ref { return akskill.Ref{Name: name, Source: "file"} }

// mf 构造 MapFS 文件项。
func mf(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }

func skillFS() fstest.MapFS {
	return fstest.MapFS{
		"_shared/skills/sop/SKILL.md": mf("---\nname: SOP\ndescription: 通用诊断流程\n---\n\n流程正文"),
		"os-basics/skills/net-detect/SKILL.md": mf("---\nname: 网络检测\ndescription: 网络攻击检测方法\nmode: on_demand\n---\n\n检测方法论正文"),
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

// TestGetFullBodyStripped Get 返回全文（静态注入语义不变）；Body 剥离 frontmatter（决策式 Content）。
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

// TestDecisionProvider 决策式加载：Resolve 剥离正文+校验存在；别名归一（frontmatter name → 目录名）。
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
	// 别名归一：展示名「网络检测」→ 目录名 net-detect
	if n, ok := p.CanonicalName("网络检测"); !ok || n != "net-detect" {
		t.Fatalf("别名归一失败: %q %v", n, ok)
	}
	metas, err := p.ListSkills(context.Background())
	if err != nil || len(metas) != 2 {
		t.Fatalf("ListSkills 异常: %v %v", metas, err)
	}
}
