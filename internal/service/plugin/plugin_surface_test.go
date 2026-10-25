// 插件工具授权面判据（批次四百四十三：供应链透明面）。
//
// 钉住的是**聚合口径**（包整体放开了什么），不是单专家的授权（那个由最小权限 lint
// 管）：① 只读工具的包 ⇒ 无变更面标记；② 含变更面工具 ⇒ 精确点名；③ `allow: []`
// （全量授予）⇒ 工具不可枚举 ⇒ 记 `server/*` 且按最坏标记变更面。
package plugin

import (
	"context"
	"os"
	"path/filepath"
	"strings"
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

// TestInstallGatesDestructiveToolGrants 供应链闸（批次四百四十三）：包带入**变更面
// （破坏性）工具授权** ⇒ 装之前拦，并说清带进来的是什么。
//
// ⭐ 为什么这道闸值得有：「装包 = 放开一批工具」——管理员必须**知情同意**。
// 之前只有**展示面**（装完才看得到），没有**预防面**（装之前就得知道）。
func TestInstallGatesDestructiveToolGrants(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	ctx := context.Background()

	// 造一个授权了变更面工具的包（ask-ops/run_approved_command 是变更面工具，
	// 判定单源 = common.DestructiveTools）。
	bundle := mkBundle(t, t.TempDir(), "demo")
	agentYAML := "slug: specialists/demo-pod\nname: Pod\nlayer: expert\nkind: stub\n" +
		"tools:\n  - server: ask-ops\n    allow:\n      - run_approved_command\n"
	if err := os.WriteFile(filepath.Join(bundle, "demo", "pod", "agent.yaml"), []byte(agentYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	// 未确认 ⇒ 拒，并点名带进来的变更面工具；且**不得落盘**。
	_, err := svc.Install(ctx, filepath.Join(bundle, "demo"), "", false, false, "t")
	if err == nil {
		t.Fatal("带入变更面工具授权时应拒（知情同意闸）")
	}
	if !strings.Contains(err.Error(), "run_approved_command") {
		t.Fatalf("拒绝信息应点名变更面工具: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "demo")); err == nil {
		t.Fatal("被闸拦下时不得激活包目录")
	}
	// 知情同意（allow_destructive_tools）⇒ 放行。
	if _, err := svc.Install(ctx, filepath.Join(bundle, "demo"), "", false, true, "t"); err != nil {
		t.Fatalf("确认后应放行: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "demo")); err != nil {
		t.Fatal("确认后应激活包目录")
	}
}

// TestInstallAllowsReadOnlyToolGrants 只读授权的包**不该**被闸拦（不误伤）。
func TestInstallAllowsReadOnlyToolGrants(t *testing.T) {
	svc, _, _ := pluginFixture(t)
	ctx := context.Background()
	bundle := mkBundle(t, t.TempDir(), "demo")
	agentYAML := "slug: specialists/demo-pod\nname: Pod\nlayer: expert\nkind: stub\n" +
		"tools:\n  - server: ask-ops\n    allow:\n      - probe_host\n"
	if err := os.WriteFile(filepath.Join(bundle, "demo", "pod", "agent.yaml"), []byte(agentYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Install(ctx, filepath.Join(bundle, "demo"), "", false, false, "t"); err != nil {
		t.Fatalf("只读授权不该被闸拦: %v", err)
	}
}
