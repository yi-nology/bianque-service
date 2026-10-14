package runner

// 目标双态渲染（批次三百三十九追加）：集群绑定会话渲染「目标集群」，主机会话渲染
// 「目标机」——此前集群会话只有空「目标机：」行，专家无从得知会话绑定了哪个集群
//（sess-1014-2ev2knq7 实弹：k8s-health 拿到 cluster=rd2 绑定仍按 k8sgpt sidecar
// 缺省集群诊断并高置信下「不存在」结论）。

import (
	"strings"
	"testing"
)

func TestAssembleTargetDualState(t *testing.T) {
	r := testRunnerForTools(t)
	def, ok := r.reg.Get("specialists/io-analysis")
	if !ok {
		t.Fatal("io-analysis 未注册")
	}
	// host 会话：目标机照旧渲染，无目标集群行。
	_, q, _, _ := r.assembleSegs(def, RunRequest{AgentSlug: def.Slug, Host: "h1"})
	if !strings.Contains(q, "目标机：h1") || strings.Contains(q, "目标集群") {
		t.Fatalf("host 会话目标行异常: %q", q)
	}
	// 集群会话：渲染目标集群，不再留空目标机行。
	_, q2, _, _ := r.assembleSegs(def, RunRequest{AgentSlug: def.Slug, Cluster: "rd2"})
	if !strings.Contains(q2, "目标集群：rd2") || strings.Contains(q2, "目标机") {
		t.Fatalf("集群会话目标行异常: %q", q2)
	}
}
