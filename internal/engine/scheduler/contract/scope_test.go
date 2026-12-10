// 专家可用判定唯一入口单测（批次六百二十六）：全局 ∧ 用户作用域，拒绝原因可区分。
package contract

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

func TestExpertEnabledLayers(t *testing.T) {
	plug := agents.NewPlugboard([]string{"a", "b"}, map[string]bool{"b": true}) // b 全局停用
	d := &Deps{Plug: plug}
	scoped := agents.WithAssetScope(context.Background(),
		&agents.AssetScope{Experts: map[string]bool{"a": true}}) // a 本人关闭

	if ExpertEnabled(context.Background(), d, "a") != true {
		t.Fatal("无用户作用域时 a 应可用（只看全局）")
	}
	if ExpertEnabled(scoped, d, "a") {
		t.Fatal("本人关闭的 a 应不可用")
	}
	if ExpertEnabled(context.Background(), d, "b") || ExpertEnabled(scoped, d, "b") {
		t.Fatal("全局停用的 b 任何情况下都不可用（用户不能越权打开）")
	}
	// 未登记 slug：全局视图视为启用（注册表校验是它的错误路径）；用户作用域未列即可用。
	if !ExpertEnabled(context.Background(), d, "ghost") {
		t.Fatal("未登记但全局启用 ⇒ 放行（与 Plugboard 既有无存在性语义一致）")
	}
	// ctx 无作用域 + nil Deps：保守拒绝。
	if ExpertEnabled(context.Background(), nil, "a") {
		t.Fatal("nil Deps 应拒绝")
	}
}

func TestDispatchDeniedReason(t *testing.T) {
	plug := agents.NewPlugboard([]string{"a", "b"}, map[string]bool{"b": true})
	d := &Deps{Plug: plug}
	scoped := agents.WithAssetScope(context.Background(), &agents.AssetScope{Experts: map[string]bool{"a": true}})

	if got := DispatchDeniedReason(scoped, d, "a"); got != "disabled_by_user_scope" {
		t.Fatalf("本人关闭原因应区分: %q", got)
	}
	if got := DispatchDeniedReason(context.Background(), d, "b"); got != "disabled_by_operator" {
		t.Fatalf("全局停用原因应区分: %q", got)
	}
	if got := DispatchDeniedReason(context.Background(), d, "a"); got != "" {
		t.Fatalf("可用项不应有拒绝原因: %q", got)
	}
}

// 内置链可用判定（批 680）：链没有全局插拔面，只剩本人作用域——包禁用派生到
// Chains 集后，包内链必须一并不可绑定/触发；未列/无作用域即可用。
func TestChainEnabledLayers(t *testing.T) {
	if !ChainEnabled(context.Background(), "workflow/k8s-audit") {
		t.Fatal("无用户作用域时链应可用")
	}
	scoped := agents.WithAssetScope(context.Background(),
		&agents.AssetScope{Chains: map[string]bool{"workflow/k8s-audit": true}})
	if ChainEnabled(scoped, "workflow/k8s-audit") {
		t.Fatal("本人作用域禁用的链应不可用")
	}
	if !ChainEnabled(scoped, "workflow/perf-tuning") {
		t.Fatal("未列出的链不应被连坐")
	}
}
