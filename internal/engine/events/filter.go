// filter.go —— 报告档帧白名单**单源**（批C1）。
//
// 「报告档只放行哪几帧」此前没有单一判据：消费端（主 API frames=report、extapi
// 报告档导出）各写各的 switch，帧面漂移无人拦截。本包把白名单落成 AllowReportFrame
// 单源，extapi（批C2）经 AllowExtAPIFrame 复用同一张表——报告帧收录面只有这一处。
//
// 白名单四帧（值一律引用上游常量，不复制字面量）：
//
//	turn_started   轮次开（报告卡头）
//	report_delta   终报增量（报告体流式拼装）
//	step_finished  环节完结（报告章节边界）
//	turn_ended     轮次收（报告卡尾/收齐信号）
//
// 过程帧（text_delta/reasoning_delta/tool_call/tool_result/step_started…）不属
// 报告档，任何白名单消费方不得放行。
package events

import "github.com/yi-nology/goagent-kernel/eventbus"

// AllowReportFrame 报告档帧白名单判定：仅 turn_started/report_delta/step_finished/
// turn_ended 四帧放行。主 API frames=report 的 JSON 回填与 SSE emit、以及 extapi
// 的报告档形态全部经此判定，不各自维护放行表。
func AllowReportFrame(eventType string) bool {
	switch eventType {
	case eventbus.EventTurnStarted, eventbus.EventReportDelta, eventbus.EventStepFinished, eventbus.EventTurnEnded:
		return true
	}
	return false
}

// AllowExtAPIFrame extapi 帧闸（批C2 消费面，本批先落单源）：报告四帧恒放行
// （复用 AllowReportFrame）；text_delta 仅非 reportOnly 形态放行；其余一概拦下。
//
// 过滤时机口径（评审 I-1 挂账，批C2 现场结论）：extapi 侧过滤发生在**取页后**
// （回放循环 500/页翻页取尽，不是单窗语义）——密集单类型带不会造成「窗内零
// 白名单帧」的假放尽，等价于全量拉取后内存过滤，extapi replayMaxFrames=20000
// 防御上限兜底；repo 级 WHERE type IN 白名单下推留待后续批次。窗式消费方
// （主 API JSON before/after 取页后过滤）若沿用本表，须警惕单窗假放尽问题。
func AllowExtAPIFrame(eventType string, reportOnly bool) bool {
	if AllowReportFrame(eventType) {
		return true
	}
	return !reportOnly && eventType == eventbus.EventTextDelta
}
