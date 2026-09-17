package scheduler

// A7 检查源适配器（2026-09-15-a5-a7-kickoff-decision 决策点 5）：k8sgpt analyze 输出
// → 统一 Finding 信封（patrolFinding），patrolAnalyzerFirst 按域声明源分区采集。
// 真实 schema 于 2026-09-15 自 k8sgpt 0.4.39 `serve --mcp --mcp-http` 实弹采集
//（kind 集群 + CrashLoopBackOff Pod），测试夹具即真实输出。

import (
	"encoding/json"
	"strings"
)

// MCPK8sgpt k8sgpt 检查源 server 名（mcp.servers 键；url 模式挂载，见 k8s-pack README）。
const MCPK8sgpt = "k8sgpt"

// patrolFinding 统一 Finding 信封：sysprobe run_analyzers 原生形态，k8sgpt 映射产物共形。
type patrolFinding struct {
	AnalyzerID string `json:"analyzer_id"`
	Group      string `json:"group"`
	Severity   int    `json:"severity"`
	Title      string `json:"title"`
	Evidence   string `json:"evidence"`
	Suggestion string `json:"suggestion"`
}

// k8sgptWorkloadKinds workload/节点类 kind → severity 3（其余 2）。k8sgpt 无 severity
// 概念——此映射是文档化约定（解释层可复核证据原文，不盲信分档）。
var k8sgptWorkloadKinds = map[string]bool{
	"Pod": true, "Deployment": true, "ReplicaSet": true, "StatefulSet": true,
	"DaemonSet": true, "Job": true, "CronJob": true, "Node": true,
}

func k8sgptSeverity(kind string) int {
	if k8sgptWorkloadKinds[kind] {
		return 3
	}
	return 2
}

// mapK8sgptFindings 把 k8sgpt analyze 的 JSON 输出映射为统一 Finding 信封。
// 一条 result = 一个问题对象（kind/name + error 文本数组）；analyzer_id = kind/name
// （解释子步「逐条对应 analyzer_id」契约的键）。findings 是证据不是结论——suggestion
// 留空由解释子步产出（analyzer_first 语义）。ok=false = 输出不可解析或**错误信封**
// （k8sgpt 侧集群不可达/kubeconfig 缺失等经 MCP 以 JSON 体返回——零值结构解析成功会把
// 故障谎报成「零 findings 全部通过」，必须触发整体回落，与 sysprobe 路径 env.Error 防御对称）。
func mapK8sgptFindings(out string, groups []string) ([]patrolFinding, bool) {
	var env struct {
		Status   string `json:"status"`
		Problems int    `json:"problems"`
		Error    string `json:"error"`
		Results  []struct {
			Kind  string `json:"kind"`
			Name  string `json:"name"`
			Error []struct {
				Text string `json:"Text"`
			} `json:"error"`
			Details string `json:"details"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		return nil, false
	}
	// 错误信封判定：显式 error 键、status 为错误态或缺失（正常输出恒带
	// status=ProblemDetected|OK；解析出 status 空的零值结构=错误体而非健康集群）。
	if env.Error != "" || env.Status == "" ||
		(env.Status != "ProblemDetected" && env.Status != "OK" && env.Status != "success") {
		return nil, false
	}
	group := "k8s"
	if len(groups) > 0 {
		group = groups[0] // 信封按组归并；k8s-pack v1 单组声明
	}
	findings := make([]patrolFinding, 0, len(env.Results))
	for _, r := range env.Results {
		texts := make([]string, 0, len(r.Error))
		title := ""
		for _, e := range r.Error {
			if e.Text == "" {
				continue
			}
			if title == "" {
				title = e.Text
			}
			texts = append(texts, e.Text)
		}
		if title == "" {
			continue // 无 error 文本的 result 不构成 finding（如实丢弃，不编造）
		}
		if runes := []rune(title); len(runes) > 160 { // 按字节截断会切断 UTF-8 序列出乱码
			title = string(runes[:160])
		}
		ev := strings.Join(texts, "\n")
		if r.Details != "" {
			ev += "\n" + r.Details
		}
		findings = append(findings, patrolFinding{
			AnalyzerID: r.Kind + "/" + r.Name,
			Group:      group,
			Severity:   k8sgptSeverity(r.Kind),
			Title:      title,
			Evidence:   ev,
		})
	}
	return findings, true
}
