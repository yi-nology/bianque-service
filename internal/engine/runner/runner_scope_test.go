// 用户可用面在 Runner 的消费面单测（批次六百二十六）：技能剔除 / 链钉扎被禁失败 /
// MCP 禁用合并（含集群变体按基名）。
package runner

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

func scopedRunner(t *testing.T, scope *agents.AssetScope) (*Runner, *agents.AgentDef) {
	t.Helper()
	r := pinnedSeedRunner(t)
	def, ok := r.reg.Get("specialists/security-assistant")
	if !ok {
		t.Fatal("security-assistant 未注册")
	}
	_ = scope
	return r, def
}

func TestAssembleDropsUserDisabledSkill(t *testing.T) {
	r, def := scopedRunner(t, nil)
	ctx := agents.WithAssetScope(context.Background(), &agents.AssetScope{
		Skills: map[string]bool{"security-ssh-attack": true},
	})
	_, _, onDemand, _ := r.assembleSegs(ctx, def, RunRequest{AgentSlug: def.Slug, Host: "h1"})
	if containsStr(onDemand, "security-ssh-attack") {
		t.Fatalf("本人关闭的技能不应进 on_demand 名单: %v", onDemand)
	}
	// 无作用域时基线仍在（证明上面的差异确由作用域造成）。
	_, _, base, _ := r.assembleSegs(context.Background(), def, RunRequest{AgentSlug: def.Slug, Host: "h1"})
	if !containsStr(base, "security-ssh-attack") {
		t.Fatalf("基线应保留该技能: %v", base)
	}
}

func TestRunRejectsUserDisabledPinnedSkill(t *testing.T) {
	r, def := scopedRunner(t, nil)
	ctx := agents.WithAssetScope(context.Background(), &agents.AssetScope{
		Skills: map[string]bool{"security-ssh-attack": true},
	})
	_, err := r.Run(ctx, RunRequest{AgentSlug: def.Slug, Host: "h1", PinnedSkills: []string{"security-ssh-attack"}})
	if err == nil || !strings.Contains(err.Error(), "链钉扎技能") {
		t.Fatalf("钉扎技能被本人关闭应如实失败: %v", err)
	}
}

func TestMCPDisabledMergesScopeAndVariants(t *testing.T) {
	r := NewRunner(nil, nil, nil).WithMCPDisabled(map[string]bool{"global-off": true})
	ctx := agents.WithAssetScope(context.Background(), &agents.AssetScope{
		MCPs: map[string]bool{"mine-off": true},
	})
	if !r.mcpOff(ctx, "global-off") || !r.mcpOff(ctx, "mine-off") {
		t.Fatal("全局与本人禁用都应命中")
	}
	if !r.mcpOff(ctx, "mine-off@cluster-b") {
		t.Fatal("集群变体应按基名命中本人禁用")
	}
	if r.mcpOff(ctx, "argus") {
		t.Fatal("未禁用项不应命中")
	}
	merged := r.mcpDisabledFor(ctx)
	if !merged["global-off"] || !merged["mine-off"] || len(merged) != 2 {
		t.Fatalf("合并集应含全局+本人: %+v", merged)
	}
	// 无作用域 ⇒ 返回原 map（零拷贝路径）。
	base := r.mcpDisabledFor(context.Background())
	if len(base) != 1 || !base["global-off"] {
		t.Fatalf("无作用域应返回全局原集: %+v", base)
	}
}
