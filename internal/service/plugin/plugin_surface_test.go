// 插件工具授权面判据（批次四百四十三：供应链透明面）。
//
// 钉住的是**聚合口径**（包整体放开了什么），不是单专家的授权（那个由最小权限 lint
// 管）：① 只读工具的包 ⇒ 无变更面标记；② 含变更面工具 ⇒ 精确点名；③ `allow: []`
// （全量授予）⇒ 工具不可枚举 ⇒ 记 `server/*` 且按最坏标记变更面。
package plugin

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// surfaceFixture 造一个含两个专家的快照（一个只读授权、一个含变更面授权）。
func surfaceFixture(t *testing.T, allowFull bool) (*PluginSvc, string) {
	t.Helper()
	svc, root, _ := pluginFixture(t)
	reg, err := agents.NewRegistry([]*agents.AgentDef{
		{Slug: "specialists/ro", Name: "RO", Layer: "expert", Kind: agents.KindStub,
			Tools: []agents.ToolGrant{{Server: "ask-ops", Allow: []string{"probe_host"}}}},
		{Slug: "specialists/mut", Name: "MUT", Layer: "expert", Kind: agents.KindStub,
			Tools: []agents.ToolGrant{{Server: "ask-ops", Allow: []string{"run_approved_command"}}}},
		{Slug: "specialists/full", Name: "FULL", Layer: "expert", Kind: agents.KindStub,
			Tools: []agents.ToolGrant{{Server: "ask-ops", Allow: nil}}},
	}, 4)
	if err != nil {
		t.Fatal(err)
	}
	experts := []string{"specialists/ro", "specialists/mut"}
	if allowFull {
		experts = append(experts, "specialists/full")
	}
	svc.store.Store(&agents.Snapshot{
		Reg: reg,
		Metas: []agents.PackMeta{{
			Name: "demo", Source: agents.PackSourceMarket, Experts: experts,
		}},
	})
	return svc, root
}

func TestToolSurfaceAggregatesGrants(t *testing.T) {
	svc, _ := surfaceFixture(t, false)
	surface, err := svc.ToolSurface(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	if surface.Grants != 2 {
		t.Fatalf("应汇总 2 条授权，实得 %d", surface.Grants)
	}
	if len(surface.Servers) != 1 || surface.Servers[0] != "ask-ops" {
		t.Fatalf("server 清单应升序且唯一: %v", surface.Servers)
	}
	if len(surface.Tools) != 2 {
		t.Fatalf("应汇总 2 个工具: %v", surface.Tools)
	}
	// 变更面工具应被点名（破坏性清单单源 = common.DestructiveTools）。
	if len(surface.Destructive) != 1 || surface.Destructive[0] != "ask-ops/run_approved_command" {
		t.Fatalf("变更面工具应被精确点名: %v", surface.Destructive)
	}
	// 摘要可读。
	if surface.Summary() == "" {
		t.Fatal("摘要不应为空")
	}
}

func TestToolSurfaceFullGrantIsWildcard(t *testing.T) {
	svc, _ := surfaceFixture(t, true)
	surface, err := svc.ToolSurface(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	// allow 空 = 全量授予 ⇒ 记 server/*（工具不可枚举）。
	found := false
	for _, t := range surface.Tools {
		if t == "ask-ops/*" {
			found = true
		}
	}
	if !found {
		t.Fatalf("全量授予应记 server/*: %v", surface.Tools)
	}
	// 该 server 含变更面工具 ⇒ 按最坏记入变更面（不可枚举 ⇒ 不假装能列全）。
	found = false
	for _, d := range surface.Destructive {
		if d == "ask-ops/*" {
			found = true
		}
	}
	if !found {
		t.Fatalf("全量授予且含变更面工具 ⇒ 应按最坏标记: %v", surface.Destructive)
	}
}

func TestToolSurfacePackageNotInstalled(t *testing.T) {
	svc, _ := surfaceFixture(t, false)
	surface, err := svc.ToolSurface(context.Background(), "ghost")
	if err != nil {
		t.Fatalf("未装包应回空面而非报错: %v", err)
	}
	if !surface.Empty() {
		t.Fatalf("未装包应为空面: %+v", surface)
	}
}
