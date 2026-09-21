package scheduler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// toolPairer tool_call/tool_result 配对器（单环节一个）。
// 主路径：agentrun Event 自 v0.10.3 透传原生 CallID，声明/结果精确直配——eino ToolsNode
// 默认并行执行同名工具，靠相邻顺序或按名 FIFO 在乱序下会张冠李戴（观测面假告警之源）。
// 兜底：native 为空的异常事件流退按名 FIFO（fallbackLoads 计数可观测）。
// 违规批注：IdentityGuard 在工具执行期按 args digest 联查 open 声明写 verdict，结果配对带回。
// 并发：call/result 在 drain 循环顺序回调，但 annotateViolation 来自并行工具 goroutine——全程持锁。
type toolPairer struct {
	mu           sync.Mutex
	seq          int
	open         map[string]*toolCallStart // 短 ID → 记录
	openNative   map[string]string         // 原生 CallID → 短 ID
	fifo         map[string][]string       // 工具名 → 短 ID 队列（仅 native 空的声明入队）
	violByDigest map[string]string         // args digest → 短 ID（违规批注联查）
	fallbacks    int                       // FIFO 兜底配对次数
}

type toolCallStart struct {
	id      string
	tool    string
	start   time.Time
	digest  string // 声明参数指纹（ violByDigest 反查清理用）
	verdict string // 身份守卫批注（name_mismatch/checksum_mismatch），无违规为空
}

type pairedCall struct {
	ID      string
	Start   time.Time
	Verdict string // 声明上已批注的违规类型（无则空）
}

func newToolPairer() *toolPairer {
	return &toolPairer{
		open:         map[string]*toolCallStart{},
		openNative:   map[string]string{},
		fifo:         map[string][]string{},
		violByDigest: map[string]string{},
	}
}

// call 工具调用声明：返回环节内单调递增短 ID（t1..，事件面/时间线渲染用）。
func (p *toolPairer) call(native, name, argsDigest string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.seq++
	id := fmt.Sprintf("t%d", p.seq)
	p.open[id] = &toolCallStart{id: id, tool: name, start: time.Now(), digest: argsDigest}
	if native != "" {
		p.openNative[native] = id
	} else {
		p.fifo[name] = append(p.fifo[name], id)
	}
	if argsDigest != "" {
		p.violByDigest[argsDigest] = id
	}
	return id
}

// result 工具返回配对：native 直配优先，未命中退 FIFO；无匹配如实 ok=false（重试边界/重复结果）。
func (p *toolPairer) result(native, name string) (pairedCall, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	id := ""
	if native != "" {
		id = p.openNative[native]
		delete(p.openNative, native)
	}
	if id == "" {
		if q := p.fifo[name]; len(q) > 0 {
			id = q[0]
			p.fifo[name] = q[1:]
			p.fallbacks++
		}
	}
	rec, ok := p.open[id]
	if !ok {
		return pairedCall{}, false
	}
	delete(p.open, id)
	if rec.digest != "" {
		delete(p.violByDigest, rec.digest) // 已收口声明不再接受迟到批注
	}
	return pairedCall{ID: rec.id, Start: rec.start, Verdict: rec.verdict}, true
}

// annotateViolation 身份守卫违规批注：按 args digest 联查 open 声明写 verdict。
// 已知边界：同轮同名同参并行调用 digest 相同，批注落到后声明者（先到先得亦无差——verdict 同值）。
func (p *toolPairer) annotateViolation(argsDigest, kind string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	id, ok := p.violByDigest[argsDigest]
	if !ok {
		return "", false
	}
	if rec, ok := p.open[id]; ok {
		rec.verdict = kind
	}
	return id, true
}

// openCount 环节内未收口声明数（watchdog 泄漏判定的对照口径）。
func (p *toolPairer) openCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.open)
}

// fallbackLoads FIFO 兜底配对次数（应恒为 0——恒 0 说明原生 CallID 链路健康）。
func (p *toolPairer) fallbackLoads() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.fallbacks
}

// argsDigest 参数指纹（sha256 前 16 hex）：违规批注与 OTel span 的声明联查键。
func argsDigest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:16]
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
		Conclusion: fmt.Sprintf("%s：%v", degradedMark, err),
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

// interruptedCauseText 编排 ctx 中止原因的人话（P1-3 中断占位）。
func interruptedCauseText(ctx context.Context) string {
	return interruptedCauseTextCause(context.Cause(ctx))
}

// interruptedCauseTextCause 取消原因值 → 人话（测试可直测，不经 ctx）。
func interruptedCauseTextCause(cause error) string {
	switch {
	case cause == ErrUserCancelled:
		return "用户取消"
	case cause == ErrSteered:
		return "用户接管"
	case errors.Is(cause, ErrSessionDeadline):
		return "会话超时"
	case cause != nil:
		return "编排中止（" + cause.Error() + "）"
	default:
		return "进程停机"
	}
}

// interruptedReport 中断占位报告（P1-3）：与 degradedReport 同构的低置信占位——结论
// 写明被中断（区别于「失败/未确认」），调用方按既有降级语义聚合，不编造产出。
func interruptedReport(defName, cause string) protocol.Report {
	return protocol.Report{
		AgentName:  defName,
		Domain:     "未知",
		Symptom:    "检测对象：未知。该域环节在执行中被中断。",
		Conclusion: fmt.Sprintf("该域环节被中断（%s），无产出或产出不完整", cause),
		Evidence: []protocol.Evidence{{
			Tool:           "scheduler",
			Snippet:        "interrupted reason=" + cause,
			Interpretation: "中断占位报告：产出不完整，续跑轮须重新评估本域",
		}},
		Recommendation: &protocol.Rec{Action: protocol.ActionNone},
		Confidence:     protocol.ConfidenceLow,
		Summary:        "该域环节被中断（" + cause + "），续跑时请重新评估",
		Scope:          "in",
	}
}

// approvalToStep 审批终态 → 审批环节状态。
func approvalToStep(status string) string {
	switch status {
	case model.ApprovalApproved:
		return stepApproved
	case model.ApprovalRejected:
		return stepRejected
	case model.ApprovalCancelled:
		return stepCancelled
	default:
		return stepExpired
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
