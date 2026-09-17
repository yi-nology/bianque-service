package scheduler

import (
	"strings"
	"testing"
)

// 夹具 = k8sgpt 0.4.39 `serve --mcp --mcp-http` 对 kind 集群（CrashLoopBackOff Pod）
// 实弹采集的真实 analyze 输出（2026-09-15，explain=false）。schema 漂移时本测试红。
const k8sgptRealOutput = `{
  "provider": "", "errors": null, "status": "ProblemDetected", "problems": 2,
  "results": [
    {
      "kind": "Pod", "name": "default/bianque-a7-broken",
      "error": [
        {"Text": "the termination reason is Error exitCode=1 container=broken pod=bianque-a7-broken", "KubernetesDoc": "", "Sensitive": []}
      ],
      "details": "", "parentObject": ""
    },
    {
      "kind": "ConfigMap", "name": "kube-public/cluster-info",
      "error": [
        {"Text": "ConfigMap cluster-info is not used by any pods in the namespace", "KubernetesDoc": "", "Sensitive": []}
      ],
      "details": "", "parentObject": ""
    }
  ]
}`

func TestMapK8sgptFindingsRealShape(t *testing.T) {
	fs, ok := mapK8sgptFindings(k8sgptRealOutput, []string{"k8s"})
	if !ok {
		t.Fatal("真实 schema 应可解析")
	}
	if len(fs) != 2 {
		t.Fatalf("应产出 2 条 finding, got %d", len(fs))
	}
	// Pod（workload 类）→ severity 3；ConfigMap → 2。
	if fs[0].Severity != 3 || fs[1].Severity != 2 {
		t.Fatalf("severity 分档不符: %d/%d", fs[0].Severity, fs[1].Severity)
	}
	if fs[0].AnalyzerID != "Pod/default/bianque-a7-broken" {
		t.Fatalf("analyzer_id 应为 kind/name: %q", fs[0].AnalyzerID)
	}
	if fs[0].Group != "k8s" {
		t.Fatalf("group 应取声明组: %q", fs[0].Group)
	}
	if !strings.Contains(fs[0].Evidence, "exitCode=1") {
		t.Fatalf("evidence 应保留 error 原文: %q", fs[0].Evidence)
	}
	if fs[0].Suggestion != "" {
		t.Fatalf("suggestion 应留空由解释层产出: %q", fs[0].Suggestion)
	}
}

// 健康集群（status 非 ProblemDetected、results 空）→ 零 findings 但可解析。
func TestMapK8sgptFindingsHealthy(t *testing.T) {
	out := `{"provider":"","errors":null,"status":"OK","problems":0,"results":[]}`
	fs, ok := mapK8sgptFindings(out, []string{"k8s"})
	if !ok || len(fs) != 0 {
		t.Fatalf("健康集群应零 findings 可解析: ok=%v n=%d", ok, len(fs))
	}
}

// 输出不可解析 → ok=false（调用方回落全量路径）。
func TestMapK8sgptFindingsUnparsable(t *testing.T) {
	if _, ok := mapK8sgptFindings("不是 JSON", []string{"k8s"}); ok {
		t.Fatal("不可解析输出应返回 false")
	}
	// 错误信封（k8sgpt 侧集群不可达等）：可解析但必须判 false——否则零 findings 会被
	// 当「全部通过」谎报（实弹审计 Critical）。
	if _, ok := mapK8sgptFindings(`{"error":"kubeconfig 缺失"}`, []string{"k8s"}); ok {
		t.Fatal("显式 error 信封应返回 false")
	}
	if _, ok := mapK8sgptFindings(`{"provider":"","errors":null}`, []string{"k8s"}); ok {
		t.Fatal("status 缺失的零值结构应返回 false")
	}
}
