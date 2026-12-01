package compact

// 跨轮对话记忆面：历史装配（compact 簇内部）。
//
// 「用户输入事件出口」不在本文件——那是宿主发布面（PublishUserInput 等三个
// *Scheduler 方法），与压缩/装配不是同一件事，仍留在宿主根包。

import (
	"context"
	"encoding/json"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/textx/textutil"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

// 对话历史组装上限（P3-3 截断链单源，limits.go）：近 8 条用户输入（单条截 300 字）+
// 上一轮结论（截 1600 字）。
const (
	histMaxTurns   = contract.CapHistoryTurns
	histMaxTurnLen = contract.CapHistoryTurn
	histMaxReport  = contract.CapHistoryReport
)

// DialogueHistory 跨轮对话历史（多轮续跑的记忆面）：此前各轮用户输入 + 压缩面槽位
// （【此前诊断摘要】+【更早结论】，批次三十六）+ 上一轮系统结论。只喂 LLM 面；确定性
// 词表匹配仍用原始输入（历史文本里的「执行」「检查」等词进词表层会把任意追问误判成
// 处置/巡检意图）。首轮（无 FinalReport）返回空。
//
// 批次三十六：整块经 contract.SystemReminder 包裹（source=conversation_history）——用户输入与
// 历史结论都是不可信内容，统一转义内嵌伪造标签并声明来源；时间线等用户可见面不受影响
// （本函数只进 flowInput）。
func (cx *Compactor) DialogueHistory(ctx context.Context, sess *model.Session, curInput string) string {
	// ⚠️ 首轮判据=「无此前 user_input」（下方 len(evs)==0），**不是** FinalReport——
	//   2026-11-13 TG-8 实弹：FoldAndClearStaleReport（2026-10-30 生产实弹引入）在**新轮
	//   启动时**先折叠上轮结论再清 FinalReport ⇒ 本函数的 `FinalReport=="" 守卫`在多轮
	//   恒真 ⇒ history 恒空 ⇒ MaybeTargetMigrate 的 firstTurn 恒 true ⇒ **IP 提取永不
	//   执行、多轮目标迁移结构性失效**（e2e TG-8 红的真因）；附带「此前各轮用户输入」
	//   历史静默丢失（LLM 只剩压缩摘要）。跨模块契约断裂：守卫写于 FoldAndClear 之前，
	//   后者清位时无人回看这里的假设——**判据依赖的状态被别的模块改了，两处都静默**。
	evs, err := repo.ListEventsByType(ctx, cx.Deps().DB, sess.SessionID, eventbus.EventUserInput, histMaxTurns+1)
	if err != nil {
		cx.Logf("dialogue-history-empty session=%s reason=list-events-err err=%v", sess.SessionID, err)
		return ""
	}
	// 末一条即本轮输入（svc 在注入时发布恰好一次）：历史只保留此前各轮。
	if n := len(evs); n > 0 && userInputText(evs[n-1]) == strings.TrimSpace(curInput) {
		evs = evs[:n-1]
	}
	if len(evs) == 0 {
		// 批736 降级 Warn：首轮无历史=正常路径（每新会话首轮必打），Error 档在
		// 排障时三轮误读为故障信号（批735 实弹）。
		cx.LogWarn("dialogue-history-empty session=%s reason=no-prior-inputs", sess.SessionID)
		return "" // 无此前输入即无历史面（直构夹具语义保持不变；压缩槽随历史一并出现）
	}
	var b strings.Builder
	// 复述纪律（批次一百五十七）：多轮接力时模型曾把本块原文复述进报告「现象」字段
	//（sess-1005-afzbzq9q 实锤）——提醒体内首行显式禁止；展示层 sanitizeReportMd 兜底历史存量。
	b.WriteString("以下为系统注入的跨轮上下文：仅供本轮分析参考，禁止原样复述或摘引进报告/结论。")
	b.WriteString("【历史对话】")
	for _, ev := range evs {
		b.WriteString("\n用户：")
		b.WriteString(textutil.TruncEllipsis(userInputText(ev), histMaxTurnLen))
		// 附件附注（批次八十三）：历史轮带附件时给 LLM 留名字事实——后续追问「刚才
		// 那个日志」有据可依；正文不重复内联（内容已随当轮消费）。
		if names := attachmentNames(ev); len(names) > 0 {
			b.WriteString("（附件：" + strings.Join(names, "、") + "）")
		}
	}
	// 压缩面槽位（compact.go）：折叠/读取失败静默降级为无摘要（fail-open，不阻断编排）。
	if row, cerr := repo.GetSessionCompact(ctx, cx.Deps().DB, sess.SessionID); cerr == nil && row != nil {
		if sm := strings.TrimSpace(row.Summary); sm != "" {
			b.WriteString("\n【此前诊断摘要】")
			b.WriteString(sm)
		}
		if pend := repo.SessionCompactPendings(row); len(pend) > 0 {
			b.WriteString("\n【更早结论】")
			for _, p := range pend {
				b.WriteString("\n- ")
				b.WriteString(p)
			}
		}
	}
	// 上一轮结论段：新轮已被 FoldAndClear 清位（信息在下方压缩摘要段）——非空才写，
	// 不再把空报告拼成一个空段。
	if fr := strings.TrimSpace(sess.FinalReport); fr != "" {
		b.WriteString("\n【上一轮系统结论】")
		b.WriteString(textutil.TruncEllipsis(fr, histMaxReport))
	}
	return contract.SystemReminder("conversation_history", b.String())
}

// userInputText 从 user_input 事件 payload 取文本。
func userInputText(ev model.Event) string {
	var p struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(ev.Payload, &p); err != nil {
		return ""
	}
	return strings.TrimSpace(p.Text)
}

// attachmentNames 从 user_input 事件 payload 取附件名列表（历史附注用）；无附件返回 nil。
func attachmentNames(ev model.Event) []string {
	var p struct {
		Attachments []contract.InputAttachment `json:"attachments"`
	}
	if err := json.Unmarshal(ev.Payload, &p); err != nil {
		return nil
	}
	if len(p.Attachments) == 0 {
		return nil
	}
	names := make([]string, 0, len(p.Attachments))
	for _, a := range p.Attachments {
		if a.Filename != "" {
			names = append(names, a.Filename)
		}
	}
	return names
}
