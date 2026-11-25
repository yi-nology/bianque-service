// 资产作用域判定面单测（批次六百二十六）：nil 安全 / 集群变体按基名命中 / 签名稳定。
package agents

import (
	"context"
	"testing"
)

func TestAssetScopeNilSafe(t *testing.T) {
	var s *AssetScope
	if !s.Empty() {
		t.Fatal("nil 应视为空作用域")
	}
	if s.ExpertDisabled("x") || s.SkillDisabled("x") || s.MCPDisabled("x") {
		t.Fatal("nil 作用域不得判定任何项禁用")
	}
	if s.Signature() != "" {
		t.Fatal("nil 签名应为空")
	}
}

func TestAssetScopeMCPVariantMatchesBase(t *testing.T) {
	s := &AssetScope{MCPs: map[string]bool{"k8sgpt": true}}
	if !s.MCPDisabled("k8sgpt") {
		t.Fatal("基名应命中")
	}
	if !s.MCPDisabled("k8sgpt@cluster-b") {
		t.Fatal("集群变体应按基名命中（否则关掉 server 在集群会话静默失效）")
	}
	if s.MCPDisabled("k8sgpt-extra") {
		t.Fatal("前缀相似但非变体形态不应误命中")
	}
	if s.MCPDisabled("argus") {
		t.Fatal("未禁用项不应命中")
	}
}

func TestAssetScopeSignature(t *testing.T) {
	a := &AssetScope{Experts: map[string]bool{"b": true, "a": true}}
	b := &AssetScope{Experts: map[string]bool{"a": true, "b": true}}
	if a.Signature() != b.Signature() {
		t.Fatal("签名应与集合插入序无关")
	}
	c := &AssetScope{Experts: map[string]bool{"a": true}}
	if a.Signature() == c.Signature() {
		t.Fatal("专家集不同 ⇒ 签名不同（意图候选面缓存键要能区分）")
	}
	// 技能/MCP 不影响意图候选面：只有技能差异时签名相同（避免无谓重建）。
	d := &AssetScope{Experts: map[string]bool{"a": true, "b": true}, Skills: map[string]bool{"x": true}}
	if a.Signature() != d.Signature() {
		t.Fatal("技能集不应影响路由候选面签名")
	}
}

func TestWithAssetScopeEmptyIsNoop(t *testing.T) {
	ctx := context.Background()
	if got := AssetScopeFrom(WithAssetScope(ctx, nil)); got != nil {
		t.Fatal("空作用域不应挂进 ctx")
	}
	if got := AssetScopeFrom(WithAssetScope(ctx, &AssetScope{})); got != nil {
		t.Fatal("空集合不应挂进 ctx")
	}
	s := &AssetScope{Experts: map[string]bool{"a": true}}
	if got := AssetScopeFrom(WithAssetScope(ctx, s)); got != s {
		t.Fatal("非空作用域应原样取回")
	}
	if got := AssetScopeFrom(nil); got != nil { //nolint:staticcheck // AssetScopeFrom 约定 nil ctx=无作用域，此处显式钉该语义
		t.Fatal("nil ctx 应返回 nil")
	}
}

// TestAssetScopeChains 链维度（批 680）：禁用包派生出的内置链必须可判定，
// 且进签名（意图候选面缓存要随链集变化重建）。
func TestAssetScopeChains(t *testing.T) {
	s := &AssetScope{Chains: map[string]bool{"workflow/patrol": true}}
	if !s.ChainDisabled("workflow/patrol") {
		t.Fatal("链禁用应命中")
	}
	if s.ChainDisabled("workflow/other") {
		t.Fatal("未禁用链不应命中")
	}
	if !s.Disabled("workflow/patrol") {
		t.Fatal("Disabled 应覆盖链（绑定/运行期统一判定）")
	}
	if s.Empty() {
		t.Fatal("仅链非空的集合不应视为空作用域")
	}
	base := (&AssetScope{Experts: map[string]bool{"a": true}}).Signature()
	withChain := (&AssetScope{Experts: map[string]bool{"a": true}, Chains: map[string]bool{"workflow/x": true}}).Signature()
	if base == withChain {
		t.Fatal("链集变化必须改变签名（否则收窄候选面缓存不失效）")
	}
}

// TestExpertEnabledSingleSource 全局插拔 ∧ 本人作用域的单源判定（批 680）：
// 调度器契约与 Runner 专家闸共用本函数——全局停用必须独立生效（与作用域叠加）。
func TestExpertEnabledSingleSource(t *testing.T) {
	plug := NewPlugboard([]string{"platform/generalist", "specialists/k8s-health"}, map[string]bool{"specialists/k8s-health": true})
	ctx := context.Background()
	if !ExpertEnabled(ctx, plug, "platform/generalist") {
		t.Fatal("未停用专家应可用")
	}
	if ExpertEnabled(ctx, plug, "specialists/k8s-health") {
		t.Fatal("全局停用专家不可用")
	}
	scoped := WithAssetScope(ctx, &AssetScope{Experts: map[string]bool{"platform/generalist": true}})
	if ExpertEnabled(scoped, plug, "platform/generalist") {
		t.Fatal("本人作用域停用专家不可用")
	}
	// nil plug=全启用（存量语义），但作用域仍要判。
	if !ExpertEnabled(ctx, nil, "specialists/k8s-health") {
		t.Fatal("nil plug 视为全启用")
	}
	if !ExpertEnabled(ctx, nil, "any") {
		t.Fatal("nil plug + 无作用域应放行")
	}
}
