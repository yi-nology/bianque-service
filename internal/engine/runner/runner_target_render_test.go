package runner

// 目标双态渲染（批次三百三十九追加）：集群绑定会话渲染「目标集群」，主机会话渲染
// 「目标机」——此前集群会话只有空「目标机：」行，专家无从得知会话绑定了哪个集群
//（变体集群实测：k8s-health 拿到 cluster=cluster-b 绑定仍按 k8sgpt sidecar
// 缺省集群诊断并高置信下「不存在」结论）。

import (
	"context"
	"strings"
	"testing"

	agentkitmcp "github.com/oagentkit/mcpkit/mcp"
)

func TestAssembleTargetDualState(t *testing.T) {
	r := testRunnerForTools(t)
	def, ok := r.reg.Get("specialists/io-analysis")
	if !ok {
		t.Fatal("io-analysis 未注册")
	}
	// host 会话：目标机照旧渲染，无目标集群行。
	_, q, _, _ := r.assembleSegs(context.Background(), def, RunRequest{AgentSlug: def.Slug, Host: "h1"})
	if !strings.Contains(q, "目标机：h1") || strings.Contains(q, "目标集群") {
		t.Fatalf("host 会话目标行异常: %q", q)
	}
	// 集群会话：渲染目标集群，不再留空目标机行。
	_, q2, _, _ := r.assembleSegs(context.Background(), def, RunRequest{AgentSlug: def.Slug, Cluster: "cluster-b"})
	if !strings.Contains(q2, "目标集群：cluster-b") || strings.Contains(q2, "目标机") {
		t.Fatalf("集群会话目标行异常: %q", q2)
	}
}

// 委派段集群变体背书声明（批次三百四十一）：变体在册才声明、未配置/禁用不声明——
// 声明与工具面实况恒一致（虚声明=包侧凭证背书通道被污染，os-basics 1.9.3 消费面）。
func TestAssembleClusterVariantAnnotation(t *testing.T) {
	r := testRunnerForTools(t)
	r.pool = agentkitmcp.NewPool(
		agentkitmcp.ServerConfig{Name: "k8sgpt", URL: "http://127.0.0.1:1/mcp"},
		agentkitmcp.ServerConfig{Name: "k8sgpt@cluster-b", URL: "http://127.0.0.1:2/mcp"},
	)
	def, ok := r.reg.Get("specialists/k8s-health")
	if !ok {
		t.Fatal("k8s-health 未注册")
	}
	// 变体在册 + 绑定 cluster-b → 目标集群行 + 背书声明。
	_, q, _, _ := r.assembleSegs(context.Background(), def, RunRequest{AgentSlug: def.Slug, Cluster: "cluster-b"})
	if !strings.Contains(q, "目标集群：cluster-b") || !strings.Contains(q, "工具面集群变体：k8sgpt@cluster-b") {
		t.Fatalf("变体背书声明缺失: %q", q)
	}
	// 未配置变体的集群 → 只有目标集群行（硬证据纪律照旧的信号形态）。
	_, q2, _, _ := r.assembleSegs(context.Background(), def, RunRequest{AgentSlug: def.Slug, Cluster: "k7s"})
	if strings.Contains(q2, "工具面集群变体") {
		t.Fatalf("未配置变体不应声明: %q", q2)
	}
	// 变体被页面禁用 → 不声明（声明必须与工具面实况一致）。
	r.mcpDisabled = map[string]bool{"k8sgpt@cluster-b": true}
	_, q3, _, _ := r.assembleSegs(context.Background(), def, RunRequest{AgentSlug: def.Slug, Cluster: "cluster-b"})
	if strings.Contains(q3, "工具面集群变体") {
		t.Fatalf("禁用变体不应声明: %q", q3)
	}
}
