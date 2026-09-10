package scheduler

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
)

// toolPairer tool_call/tool_result 配对器（单环节一个）：agentrun 事件流不含原生调用 ID，
// 按工具名 FIFO 队列配对，call_id 环节内单调递增；同时记调用起点，结果事件带回耗时。
// 已知边界：同一轮内同名工具被并行调用且返回乱序时可能互换输出（同工具同参数场景影响可忽略）；
// 根治需 agentrun.Event 透传 ToolCallID（agentkit 侧能力，暂不动）。
// OnEvent 在 agentrun 的 drain 循环里顺序回调，无需加锁。
type toolPairer struct {
	seq  int
	open map[string][]toolCallStart
}

type toolCallStart struct {
	id    string
	start time.Time
}

func newToolPairer() *toolPairer {
	return &toolPairer{open: map[string][]toolCallStart{}}
}

// call 工具调用声明：分配 call_id 并入队。
func (p *toolPairer) call(name string) string {
	p.seq++
	id := fmt.Sprintf("t%d", p.seq)
	p.open[name] = append(p.open[name], toolCallStart{id: id, start: time.Now()})
	return id
}

// result 工具返回：出队最早未配对的同工具调用；无匹配（重试边界等）返回空串。
func (p *toolPairer) result(name string) (string, time.Time) {
	q := p.open[name]
	if len(q) == 0 {
		return "", time.Time{}
	}
	c := q[0]
	p.open[name] = q[1:]
	return c.id, c.start
}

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

// approvalToStep 审批终态 → 审批环节状态。
func approvalToStep(status string) string {
	switch status {
	case "approved":
		return "approved"
	case "rejected":
		return "rejected"
	case "cancelled":
		return "cancelled"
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
