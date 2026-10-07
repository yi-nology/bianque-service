// 消歧/反问挂起态结构化载体（批次一百一十八 E 项）：bq_session.pending_clarify 列
// 唯一合法形态=PendingState 的 JSON（写入端 EncodePending 单源）。批次一百一十八之前的
// 前缀协议字符串（@term:/@done:/@target:/裸关键词）读路径兼容已删（2026-10-07 兼容
// 清扫）：非 JSON 挂起值按无挂起处理——挂起态是瞬态（澄清等待用户答复），跨版本
// 存量行早已随会话终态/预算超时结算完毕。
package scheduler

import (
	"encoding/json"
	"strings"
)

// PendingState 挂起态（列内容唯一合法形态=本结构的 JSON；导出=测试与跨包文档消费的明面契约）。
type PendingState struct {
	Kind  string `json:"k"`            // disambig|term|done|target
	Word  string `json:"w,omitempty"`  // 消歧关键词（disambig）/ 被反问词条（term）/ 抑制词条（done）
	Stage string `json:"st,omitempty"` // target 反问推进态：ask|host|cluster
	Orig  string `json:"o,omitempty"`  // 被反问中断的原路由（term/target 消解后恢复用）
	Plan  string `json:"p,omitempty"`  // "1"=原决策点带方案意图（term/target）
}

// pending kinds（状态机显式词表；route.go resolveClarifyPending 按此分派）。
const (
	pendingDisambig = "disambig" // 裸消歧关键词：下一轮按 ResolveClarify 分支衔接
	pendingTerm     = "term"     // 标准化反问待消解
	pendingDone     = "done"     // 标准化反问已消解：同词条命中期间持续抑制
	pendingTarget   = "target"   // 目标确认反问（Stage 推进）
)

func EncodePending(ps PendingState) string {
	raw, _ := json.Marshal(ps)
	return string(raw)
}

// ParsePendingState 挂起值统一入口：仅认 JSON（EncodePending 产物）；非 JSON/损坏值
// 返回零值（无挂起）——三代格式读路径兼容已随 2026-10-07 兼容清扫退役。
func ParsePendingState(v string) PendingState {
	v = strings.TrimSpace(v)
	if v == "" {
		return PendingState{}
	}
	var ps PendingState
	if err := json.Unmarshal([]byte(v), &ps); err == nil && ps.Kind != "" {
		return ps
	}
	return PendingState{}
}

// pendingColumnValue 决策挂起值落列前的归一：term/target 路径的 Decision.Clarify 已是
// EncodePending 产物；消歧路径携带裸关键词（intent_routed/clarify_requested 事件 payload
// 同消费该字段，协议保持裸词）——落列统一包成 disambig JSON，列内容恒 JSON。
func pendingColumnValue(clarify string) string {
	if clarify == "" || strings.HasPrefix(clarify, "{") {
		return clarify
	}
	return EncodePending(PendingState{Kind: pendingDisambig, Word: clarify})
}
