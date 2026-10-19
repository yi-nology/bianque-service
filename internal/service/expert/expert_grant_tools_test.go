// 专家工具级授权明细测试（批次三百二十五）：List 装配 grant_tools——allow 白名单
// 展开 / allow 空=unlimited 显式位 / server 字典序（与 grants 同序稳定）。
// 夹具仿 lineage_test.go（contractFS 技能库 + AgentDef 直构）。
package expert

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/skills"
)

func TestListGrantTools(t *testing.T) {
	fsys := contractFS()
	lib, err := skills.LoadFromFS(fsys)
	if err != nil {
		t.Fatalf("lib: %v", err)
	}
	limited := &agents.AgentDef{Slug: "specialists/sec", Name: "安全", Layer: "expert", Kind: agents.KindStub,
		Tools:     []agents.ToolGrant{{Server: "sec", Allow: []string{"collect", "grep"}}},
		Pluggable: boolPtr(false)}
	unlimited := &agents.AgentDef{Slug: "specialists/ops", Name: "运维", Layer: "expert", Kind: agents.KindStub,
		Tools:     []agents.ToolGrant{{Server: "zeta"}, {Server: "alpha", Allow: []string{"a1"}}},
		Pluggable: boolPtr(false)}
	reg, err := agents.NewRegistry([]*agents.AgentDef{limited, unlimited}, 5)
	if err != nil {
		t.Fatalf("registry: %v", err)
	}
	store := &agents.SnapshotStore{}
	// Table 零值可用（BySlug 读 nil map=miss）；List 直取 snap.Table.BySlug，nil 指针会炸。
	store.Store(&agents.Snapshot{Reg: reg, Skills: lib, Table: &agents.RoutingTable{}, MCPDisabled: map[string]bool{}})
	svc := NewExpertSvc(nil, nil, store, t.TempDir(), 5)

	rows, _, _, err := svc.List(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	bySlug := map[string]ExpertRow{}
	for _, r := range rows {
		bySlug[r.Slug] = r
	}

	sec := bySlug["specialists/sec"]
	if len(sec.GrantTools) != 1 || sec.GrantTools[0].Server != "sec" || sec.GrantTools[0].Unlimited ||
		!slices.Equal(sec.GrantTools[0].Tools, []string{"collect", "grep"}) {
		t.Fatalf("allow 白名单展开不符: %+v", sec.GrantTools)
	}

	ops := bySlug["specialists/ops"]
	// server 字典序：alpha 在 zeta 前（装配排序钉死，wire 序稳定）
	if len(ops.GrantTools) != 2 || ops.GrantTools[0].Server != "alpha" || ops.GrantTools[1].Server != "zeta" {
		t.Fatalf("排序不符: %+v", ops.GrantTools)
	}
	if ops.GrantTools[0].Unlimited || !slices.Equal(ops.GrantTools[0].Tools, []string{"a1"}) {
		t.Fatalf("alpha 明细不符: %+v", ops.GrantTools[0])
	}
	// allow 空 = 全部工具：unlimited 显式位（前端免猜空列表语义）
	if !ops.GrantTools[1].Unlimited || len(ops.GrantTools[1].Tools) != 0 {
		t.Fatalf("allow 空 unlimited 位不符: %+v", ops.GrantTools[1])
	}
	// grants 平行面不受影响（兼容保留）
	if !slices.Equal(ops.Grants, []string{"alpha", "zeta"}) {
		t.Fatalf("grants 面回归: %+v", ops.Grants)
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

func mf(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }
