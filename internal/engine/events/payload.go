package events

import (
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// 事件档位（与 wire 的 level 字段同值域）。
const (
	LevelInfo  = "info"
	LevelWarn  = "warn"
	LevelError = "error"
)

// Event 是构造器的返回形态：调用方把三段原样交给 Publisher.PubEvent。
//
// Payload 仍是 map[string]any —— 上游 eventbus.Event.Payload 的类型在外部仓，
// 改不了；类型化只在本仓库内面（构造器 + IDL + 前端联合）成立。这也意味着
// 「键面正确」只能由测试钉住（payload_test.go 的 IDL 往返用例），编译器帮不上忙。
type Event struct {
	Type    string
	Level   string
	Payload map[string]any
}

// NoWaitBlocked 路由角色的一次阻塞等待被工具层拒绝（方案 §5.4）。
//
// kind=sleep|timeout|wait；param=命中的参数名；value=人话值（如 "sleep 60"、
// "timeout=300s"）。刻意不带 args 原文：拒绝已由 value 说明，而 args 可能含命令
// 全文（脱敏面）——本事件是观测面，不是取证面。
func NoWaitBlocked(agent, tool, kind, param, value string) Event {
	return Event{Type: KindNoWaitBlocked, Level: LevelWarn, Payload: map[string]any{
		"agent": agent, "tool": tool, "kind": kind, "param": param, "value": value,
	}}
}

// EffectAlert 副作用队列告警（方案 §4.2）：连续失败达阈值 / 单条转死信 / 连续认领失败 /
// 连续记账写失败（state_write_failed）。
//
// key 可为空串且**不是缺陷**：认领失败（reason=claim_failed）是队列级故障，此时连
// 「有哪些行到期」都读不出来。消费方按 reason 判读，别按 key 是否为空判读。
//
// level 由调用方给（而非在此按 reason 推断）：events 属 engine 层，不得依赖
// effects 模块（依赖方向红线），原因词表因此留在 effects 一处，视觉档位在组合根映射。
// Payload 刻意不带效果载荷正文：那里可能是待发消息内容（本事件是观测面不是取证面）。
func EffectAlert(kind, key, reason, level string, failures, parked int, lastError string) Event {
	return Event{Type: KindEffectAlert, Level: level, Payload: map[string]any{
		// 字段名 effect_id 而非裸 "key"（guardx#178 收编 `keys?` 后，裸 "key" 被
		// 键名面脱敏整值打码——幂等键不是凭证，打码会让告警失去单条归因。
		// 命名避让：键名面脱敏是保守方向，改字段名而不是放宽脱敏）。
		"kind": kind, "effect_id": key, "reason": reason,
		"failures": failures, "parked": parked, "last_error": lastError,
	}}
}

func reasoning(agent string, iteration int, text string, typ, level string) Event {
	return Event{Type: typ, Level: level, Payload: map[string]any{
		"agent": agent, "iteration": iteration, "text": text,
	}}
}

// Reasoning 过程思考的**权威快照**（分片走 ReasoningDelta，到达即吸收分片）。
func Reasoning(agent string, iteration int, text string) Event {
	return reasoning(agent, iteration, text, eventbus.EventReasoning, LevelInfo)
}

// Text agent 的中间答复正文（权威快照）。
func Text(agent string, iteration int, text string) Event {
	return reasoning(agent, iteration, text, eventbus.EventAgentText, LevelInfo)
}

func delta(agent string, iteration, seq int, text, typ string) Event {
	return Event{Type: typ, Level: LevelInfo, Payload: map[string]any{
		"agent": agent, "iteration": iteration, "seq": seq, "text": text,
	}}
}

// ReasoningDelta 思考的流式分片（seq 在 (kind,round) 内单调；text 是分片非快照）。
func ReasoningDelta(agent string, iteration, seq int, text string) Event {
	return delta(agent, iteration, seq, text, eventbus.EventReasoningDelta)
}

// TextDelta 答复的流式分片。
func TextDelta(agent string, iteration, seq int, text string) Event {
	return delta(agent, iteration, seq, text, eventbus.EventTextDelta)
}

// ToolCall 工具调用（call_id 是配对键，args 已按 contract.CapToolArgs 截断）。
func ToolCall(agent string, iteration int, tool, callID, args string) Event {
	return Event{Type: eventbus.EventToolCall, Level: LevelInfo, Payload: map[string]any{
		"agent": agent, "iteration": iteration, "tool": tool,
		"call_id": callID, "args": args,
	}}
}

// ToolResultOpts 是 tool_result 的**可选面**：零值 = 键不出现。
//
// 不用零值当缺席——latency_ms 为 0 是合法时延（亚毫秒工具），所以用指针表达「有值」。
// 其余三项（spill / call_id / identity_verdict）的语义是「非空即有值」，空串不可能
// 是合法载荷，故用值 + 判空，不为它们引入指针（指针会让调用侧多两行取址样板）。
type ToolResultOpts struct {
	// DisplayCallID 展示序号（环节内 t1..tN，时间线渲染自留）——附加键 display_id；
	// call_id 载荷语义=原生唯一 ID（watchdog 配对键契约），两键分工见批673。
	DisplayCallID   string
	SpillTruncated  bool
	Spill           string
	CallID          string
	LatencyMS       *int64
	IdentityVerdict string
	// Charts 本次调用合成的图表（刀2：前端工具卡图形化数据源）。nil=未设置时
	// 构造器仍出空数组——批613 wire 纪律：非 optional list 生产者永不得回 null。
	Charts []protocol.ChartSpec
}

// ToolResult 工具返回（result 已脱 MCP 信封并按 contract.CapToolResult 截断）。
func ToolResult(agent, tool, result string, opt ToolResultOpts) Event {
	payload := map[string]any{"agent": agent, "tool": tool, "result": result}
	if opt.SpillTruncated {
		payload["spill_truncated"] = true
	}
	if opt.Spill != "" {
		payload["spill"] = opt.Spill
	}
	if opt.CallID != "" {
		payload["call_id"] = opt.CallID
	}
	if opt.DisplayCallID != "" {
		payload["display_id"] = opt.DisplayCallID
	}
	if opt.LatencyMS != nil {
		payload["latency_ms"] = *opt.LatencyMS
	}
	if opt.IdentityVerdict != "" {
		payload["identity_verdict"] = opt.IdentityVerdict
	}
	if opt.Charts == nil {
		opt.Charts = []protocol.ChartSpec{} // 空≠null（前端 for/length 消费面）
	}
	payload["charts"] = opt.Charts
	return Event{Type: eventbus.EventToolResult, Level: LevelInfo, Payload: payload}
}

// StepFinished 环节收口（status 取值由调度器定义，非档位）。
func StepFinished(agent, status string) Event {
	return Event{Type: eventbus.EventStepFinished, Level: LevelInfo, Payload: map[string]any{
		"agent": agent, "status": status,
	}}
}

// TurnEndedResumed 中断自动续跑的轮次收口（批695）：本轮异常结束，但会话会开下一轮
// 继续（**不是**终态——session_finished 由下一轮收尾时发）。
//
// status 恒 "failed"：中断的轮次按失败定性（审计口径），resumed=true 说明会话仍在走；
// cause 是恢复面给的中断原因（进程重启/副本切换/心跳丢失）。
func TurnEndedResumed(closedBy, cause string) Event {
	return Event{Type: eventbus.EventTurnEnded, Level: LevelWarn, Payload: map[string]any{
		"status": "failed", "closed_by": closedBy, "resumed": true, "cause": cause,
	}}
}

// SessionPaused 运行暂停留痕（#28 暂停/继续）：状态已置 paused。暂停是协作式的——
// 引擎在当前波次节点跑完后才真正让行，时间线以本事件为「用户已暂停」的锚点。
func SessionPaused() Event {
	return Event{Type: KindSessionPaused, Level: LevelInfo, Payload: map[string]any{
		"status": "paused",
	}}
}

// SessionResumed 运行恢复留痕（#28）：状态回 running，引擎下一波继续同一轮。
func SessionResumed() Event {
	return Event{Type: KindSessionResumed, Level: LevelInfo, Payload: map[string]any{
		"status": "running",
	}}
}

// ApprovalReworkRequested 审批退回重跑留痕（#26）。
func ApprovalReworkRequested(approvalID, targetNode, by, note string) Event {
	return Event{Type: KindApprovalReworkRequested, Level: LevelWarn, Payload: map[string]any{
		"approval_id": approvalID, "target_node": targetNode, "by": by, "note": note,
	}}
}

// ChainRouteDecided 边级条件路由决策（#27）：三张清单均可空（非 nil）。
func ChainRouteDecided(chain, nodeID string, ports, selected, notSelected, unresolved []string) Event {
	return Event{Type: KindChainRouteDecided, Level: LevelInfo, Payload: map[string]any{
		"chain": chain, "node_id": nodeID, "ports": ports,
		"selected": selected, "not_selected": notSelected, "unresolved": unresolved,
	}}
}
