package skills

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	akskill "git.enjoye.top/enjoydream/agentkit/skill"
)

// mf 构造 MapFS 文件项。
func mf(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }

func skillFS() fstest.MapFS {
	return fstest.MapFS{
		"_shared/skills/sop/SKILL.md":          mf("---\nname: SOP\ndescription: 通用诊断流程\n---\n\n流程正文"),
		"os-basics/skills/net-detect/SKILL.md": mf("---\nname: 网络检测\ndescription: 网络攻击检测方法\nmode: on_demand\nversion: 1.2.0\nmaturity: stable\nrequires_mcp:\n  - server: ask-ops\n    tools: [get_logs]\n---\n\n检测方法论正文"),
	}
}

// TestAliasWiring 本包是 agentkit/skill 的别名薄层（实现已沉淀框架，v0.9.2）——
// 只回归 bianque 消费面可达：加载/元数据契约字段/全文与正文分离/弃用清单。
// 解析、校验、写回、区间求解的行为契约由 agentkit/skill 测试覆盖。
func TestAliasWiring(t *testing.T) {
	lib, err := LoadFromFS(skillFS())
	if err != nil {
		t.Fatal(err)
	}
	m := lib.Describe("net-detect")
	if m.Mode != ModeOnDemand || m.Maturity != MaturityStable || m.Version != "1.2.0" {
		t.Fatalf("别名常量/元数据异常: %+v", m)
	}
	if len(m.RequiresMCP) != 1 || m.RequiresMCP[0].Server != "ask-ops" || len(m.RequiresMCP[0].Tools) != 1 {
		t.Fatalf("requires_mcp 异常: %+v", m.RequiresMCP)
	}
	if lib.Describe("sop").Maturity != MaturityFrozen {
		t.Fatal("_shared 缺省 frozen 应保持")
	}
	full, _ := lib.Get("net-detect")
	body, _ := lib.Body("net-detect")
	if !strings.Contains(full, "mode: on_demand") || strings.Contains(body, "on_demand") {
		t.Fatal("Get 全文 / Body 剥离语义破坏")
	}
	if got := lib.DeprecatedExpiredInUse(map[string][]string{}, time.Now()); len(got) != 0 {
		t.Fatalf("弃用清单异常: %v", got)
	}
}

// TestLibraryAsDecisionProvider 决策式 use_skill 直接传库实例（原 DecisionProvider
// 适配层已删除：agentkit Library 自实现 Provider/Lister/AliasResolver）。
func TestLibraryAsDecisionProvider(t *testing.T) {
	lib, err := LoadFromFS(skillFS())
	if err != nil {
		t.Fatal(err)
	}
	sk, err := lib.Resolve(context.Background(), akskill.Ref{Name: "net-detect"})
	if err != nil || sk.Content != "检测方法论正文" || sk.Checksum == "" {
		t.Fatalf("Resolve 异常: %+v %v", sk, err)
	}
	if n, ok := lib.CanonicalName(context.Background(), "网络检测"); !ok || n != "net-detect" {
		t.Fatalf("别名归一失败: %q %v", n, ok)
	}
	metas, err := lib.ListSkills(context.Background())
	if err != nil || len(metas) != 2 {
		t.Fatalf("ListSkills 异常: %v %v", metas, err)
	}
}
