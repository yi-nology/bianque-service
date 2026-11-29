// 用户可用面在 Runner 的消费面单测（批次六百二十六）：技能剔除 / 链钉扎被禁失败 /
// MCP 禁用合并（含集群变体按基名）。
package runner

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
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

// TestRunRejectsExpertDeniedByGate 专家闸：Run 是全链唯一执行入口（直调与 spawn 共用），
// 必须在这里拦「全局停用 ∧ 本人作用域」——此前只在调度器契约层拦，spawn 子代理绕过。
func TestRunRejectsExpertDeniedByGate(t *testing.T) {
	r := testRunner(t, llm.NewMockChatModel()).WithExpertGate(func(ctx context.Context, slug string) bool {
		return !agents.AssetScopeFrom(ctx).ExpertDisabled(slug)
	})
	ctx := agents.WithAssetScope(context.Background(), &agents.AssetScope{
		Experts: map[string]bool{"specialists/security-assistant": true},
	})
	_, err := r.Run(ctx, baseReq("specialists/security-assistant"))
	if err == nil || !strings.Contains(err.Error(), "可用面") {
		t.Fatalf("本人关闭的专家不应被执行: %v", err)
	}
	// 同 ctx 下未禁用的专家仍可跑（证明闸只拦目标，不是全拒）。
	if _, err := r.Run(ctx, baseReq("platform/ask-ops")); err != nil {
		t.Fatalf("未禁用专家不应被误拦: %v", err)
	}
}

// TestDispatchAgentRejectsExpertDeniedByGate spawn 入口同样必须拦：不能依赖 Run 兜底
// （错误文案要能指路「我的插件」，且拒绝发生在建事件之前）。
func TestDispatchAgentRejectsExpertDeniedByGate(t *testing.T) {
	r := testRunner(t, llm.NewMockChatModel()).WithExpertGate(func(ctx context.Context, slug string) bool {
		return !agents.AssetScopeFrom(ctx).ExpertDisabled(slug)
	})
	ctx := agents.WithAssetScope(context.Background(), &agents.AssetScope{
		Experts: map[string]bool{"specialists/k8s-health": true},
	})
	if _, err := r.DispatchAgent(ctx, "sess-denied", "platform/generalist", "", "", "specialists/k8s-health", "检查内存"); err == nil ||
		!strings.Contains(err.Error(), "可用面") {
		t.Fatalf("本人关闭的专家不应被派出: %v", err)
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

// TestMCPDisabledFuncLiveRead 批718 丢失接线补齐：活读缝（组合根闭包读
// snapStore.MCPDisabled）与静态面并集；闭包换值即刻生效=页面启停经 Resync
// 换快照后新旧 Runner 都跟活，无需重建。
func TestMCPDisabledFuncLiveRead(t *testing.T) {
	off := true
	r := NewRunner(nil, nil, nil).WithMCPDisabledFunc(func() map[string]bool {
		if off {
			return map[string]bool{"live-off": true}
		}
		return nil
	})
	ctx := context.Background()
	if !r.mcpOff(ctx, "live-off") {
		t.Fatal("活读禁用应命中")
	}
	if r.mcpOff(ctx, "argus") {
		t.Fatal("未禁用项不应命中")
	}
	// 换快照语义：闭包返回值变化即刻生效（快照换新=换新 map，非原地改）。
	off = false
	if r.mcpOff(ctx, "live-off") {
		t.Fatal("闭包换值后旧禁用应失效")
	}
	// 静态 ∪ 活读并集（测试注入面与生产活读面共存）。
	r.WithMCPDisabled(map[string]bool{"static-off": true})
	off = true
	merged := r.mcpDisabledFor(ctx)
	if !merged["static-off"] || !merged["live-off"] || len(merged) != 2 {
		t.Fatalf("静态与活读应并集: %+v", merged)
	}
}

// TestDispatchAgentGateUsesSingleSource 生产同款闸（agents.ExpertEnabled）在 spawn 入口
// 同时拦全局停用与本人作用域（批 680 原始漏洞的回归锚点）。
func TestDispatchAgentGateUsesSingleSource(t *testing.T) {
	plug := agents.NewPlugboard(
		[]string{"platform/generalist", "specialists/k8s-health", "specialists/memory-analysis"},
		map[string]bool{"specialists/k8s-health": true},
	)
	r := testRunner(t, llm.NewMockChatModel()).WithExpertGate(func(ctx context.Context, slug string) bool {
		return agents.ExpertEnabled(ctx, plug, slug)
	})
	// ① 全局单专家停用 → spawn 拒。
	if _, err := r.DispatchAgent(context.Background(), "s", "platform/generalist", "", "", "specialists/k8s-health", "查内存"); err == nil ||
		!strings.Contains(err.Error(), "停用") {
		t.Fatalf("全局停用专家不应被派出: %v", err)
	}
	// ② 本人作用域停用 → spawn 拒。
	ctx := agents.WithAssetScope(context.Background(), &agents.AssetScope{
		Experts: map[string]bool{"specialists/memory-analysis": true},
	})
	if _, err := r.DispatchAgent(ctx, "s", "platform/generalist", "", "", "specialists/memory-analysis", "查内存"); err == nil ||
		!strings.Contains(err.Error(), "可用面") {
		t.Fatalf("本人停用专家不应被派出: %v", err)
	}
}
