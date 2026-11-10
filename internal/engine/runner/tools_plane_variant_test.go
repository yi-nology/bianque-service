package runner

// 集群变体 server 解析（批次三百四十）：`<base>@<集群凭证名>` 命名约定——会话绑定
// 集群且变体在册时工具面整体切换（k8sgpt 单集群 sidecar 类工具消费集群绑定）；
// 变体被禁用不回退基础面（回退=错集群诊断复发）；未配置变体走基础名（存量语义）。

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

func TestResolveClusterVariantOf(t *testing.T) {
	servers := []string{"k8sgpt", "k8sgpt@cluster-b", "ask-ops"}
	disabled := map[string]bool{"k8sgpt@106": true}

	// 绑定集群且变体在册 → 切变体。
	if got, ok := resolveClusterVariantOf(servers, disabled, "k8sgpt", "cluster-b"); got != "k8sgpt@cluster-b" || !ok {
		t.Fatalf("变体在册应切换: %q ok=%v", got, ok)
	}
	// 变体被页面禁用 → 不可用且不回退基础面。
	if got, ok := resolveClusterVariantOf(servers, disabled, "k8sgpt", "106"); ok || got != "" {
		t.Fatalf("禁用变体不得回退: %q ok=%v", got, ok)
	}
	// 变体未配置 → 基础名（存量语义，诚实性由包侧硬证据规则兜底）。
	if got, ok := resolveClusterVariantOf(servers, disabled, "k8sgpt", "k7s"); got != "k8sgpt" || !ok {
		t.Fatalf("未配置变体应回基础名: %q ok=%v", got, ok)
	}
	// 未绑定集群 → 基础名零变化。
	if got, ok := resolveClusterVariantOf(servers, disabled, "k8sgpt", ""); got != "k8sgpt" || !ok {
		t.Fatalf("未绑定集群应原样: %q ok=%v", got, ok)
	}
	// 已是变体形态的 server 名不叠加。
	if got, ok := resolveClusterVariantOf(servers, disabled, "k8sgpt@cluster-b", "cluster-b"); got != "k8sgpt@cluster-b" || !ok {
		t.Fatalf("变体名不得叠加: %q ok=%v", got, ok)
	}
	// 无变体约定的普通 server（ask-ops）不受影响。
	if got, ok := resolveClusterVariantOf(servers, disabled, "ask-ops", "cluster-b"); got != "ask-ops" || !ok {
		t.Fatalf("普通 server 应原样: %q ok=%v", got, ok)
	}
}

// 委派背书声明判定源（批次三百四十一）：只列实际会切换的变体；禁用/未配置不入列。
func TestClusterVariantServers(t *testing.T) {
	grants := []agents.ToolGrant{{Server: "k8sgpt"}, {Server: "ask-ops"}, {Server: "platform"}}
	servers := []string{"k8sgpt", "k8sgpt@cluster-b", "ask-ops"}

	got := clusterVariantServers(servers, nil, grants, "cluster-b")
	if len(got) != 1 || got[0] != "k8sgpt@cluster-b" {
		t.Fatalf("应只列 k8sgpt@cluster-b: %+v", got)
	}
	// 变体禁用 → 不入列（声明与工具面实况一致）。
	got2 := clusterVariantServers(servers, map[string]bool{"k8sgpt@cluster-b": true}, grants, "cluster-b")
	if len(got2) != 0 {
		t.Fatalf("禁用变体不应入列: %+v", got2)
	}
	// 未绑定集群 → 空。
	if got3 := clusterVariantServers(servers, nil, grants, ""); len(got3) != 0 {
		t.Fatalf("未绑定集群应为空: %+v", got3)
	}
}
