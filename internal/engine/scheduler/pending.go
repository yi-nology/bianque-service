// 消歧/反问挂起态结构化载体（批次一百一十八 E 项）：bq_session.pending_clarify 列从
// 「前缀协议字符串」（@term:/@done:/@target:/裸关键词四态，解析隐式散落在各处）升为
// 单字段 JSON——状态机显式化（会话平面批判审计在案的隐式化病灶之一）。存量行按前缀
// 协议懒解析（读路径兼容三代格式），新写入恒 JSON：跨版本滚动升级零迁移步骤。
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

// ParsePendingState 挂起值统一入口：JSON（新）→ 前缀协议（存量行）→ 裸关键词（disambig
// 既有语义）。三代一进一出，调用方只见 PendingState。
func ParsePendingState(v string) PendingState {
	v = strings.TrimSpace(v)
	if v == "" {
		return PendingState{}
	}
	var ps PendingState
	if err := json.Unmarshal([]byte(v), &ps); err == nil && ps.Kind != "" {
		return ps
	}
	if rest, ok := strings.CutPrefix(v, termAskPrefix); ok {
		w, o, p := parseTermAsk(rest)
		return PendingState{Kind: pendingTerm, Word: w, Orig: o, Plan: p}
	}
	if rest, ok := strings.CutPrefix(v, termDonePrefix); ok {
		return PendingState{Kind: pendingDone, Word: rest}
	}
	if rest, ok := strings.CutPrefix(v, targetAskPrefix); ok {
		st, o, p := parseTargetAsk(rest)
		return PendingState{Kind: pendingTarget, Stage: st, Orig: o, Plan: p}
	}
	return PendingState{Kind: pendingDisambig, Word: v}
}
