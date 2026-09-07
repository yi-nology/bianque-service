package scheduler

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
)

// planHash 方案快照哈希（防驳回后原样重提，§5.1）。
func planHash(plan *protocol.Report) string {
	raw, _ := json.Marshal(plan)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// RiskLevel 按 request_type 的风险分档（1-4，§4.2 治理闸门）。
// LLM 评估只升不降——Phase① 引擎侧给基准档，审批服务叠加上游评估后取 max。
func RiskLevel(plan *protocol.Report) int {
	switch plan.RequestType {
	case "delete", "format", "fsck", "upgrade", "shrink", "wipe":
		return 4
	case "package_install", "array_volume":
		return 3
	case "kill", "restart", "tune":
		return 2
	default:
		return 1
	}
}

// riskLevel 内部别名（调度器本地使用）。
func riskLevel(plan *protocol.Report) int { return RiskLevel(plan) }

// degradedReport 子环节失败的低置信占位（失败兜底：标注"该域 agent 失败/未确认"，不编造结论）。
func degradedReport(defName string, err error) protocol.Report {
	return protocol.Report{
		AgentName:  defName,
		Domain:     "未知",
		Symptom:    "检测对象：未知。该域 agent 调用失败/未确认。",
		Conclusion: fmt.Sprintf("该域 agent 失败/未确认：%v", err),
		Evidence: []protocol.Evidence{{
			Tool:           "runner",
			Snippet:        fmt.Sprintf("degraded err=%v", err),
			Interpretation: "失败兜底占位报告，不阻塞其余域聚合",
		}},
		Recommendation: &protocol.Rec{Action: protocol.ActionNone},
		Confidence:     protocol.ConfidenceLow,
		Summary:        "该域 agent 失败/未确认，已按失败兜底标注",
		Scope:          "in",
	}
}

// truncateStr rune 安全截断（事件载荷用）。
func truncateStr(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// approvalToStep 审批终态 → 审批环节状态。
func approvalToStep(status string) string {
	switch status {
	case "approved":
		return "approved"
	case "rejected":
		return "rejected"
	default:
		return "expired"
	}
}

// riskFromText LLM 风险评估文本 → 等级（只升不降策略中的 llm 侧值）。
func riskFromText(s string) int {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "critical":
		return 4
	case "high":
		return 3
	case "medium":
		return 2
	default:
		return 1
	}
}
