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

// reportFrameKinds 报告档白名单四帧**单源表**：AllowReportFrame 判定与 ReportFrameKinds
// 展开（repo 级 WHERE type IN 下推的 kind 集合）共此一张表——加/删一类两处自动跟随，
// 不会出现「判定放行、下推漏推」的帧面分叉。值一律引用上游常量（不复制字面量）。
var reportFrameKinds = []string{
	eventbus.EventTurnStarted,  // 轮次开（报告卡头）
	eventbus.EventReportDelta,  // 终报增量（报告体流式拼装）
	eventbus.EventStepFinished, // 环节完结（报告章节边界）
	eventbus.EventTurnEnded,    // 轮次收（报告卡尾/收齐信号）
}

// AllowReportFrame 报告档帧白名单判定：仅 turn_started/report_delta/step_finished/
// turn_ended 四帧放行。主 API frames=report 的 JSON 回填与 SSE emit、以及 extapi
// 的报告档形态全部经此判定，不各自维护放行表。
func AllowReportFrame(eventType string) bool {
	for _, k := range reportFrameKinds {
		if k == eventType {
			return true
		}
	}
	return false
}

// ReportFrameKinds 返回报告档白名单帧类型集合的副本（调用方改不到本表）。
//
// repo 级下推的消费形态（批740，C1 评审 I-1 清偿）：上层（handler/service）把本集合
// 传给 repo 的 kinds 参数，SQL 侧 WHERE type IN 取页即在白名单子集上执行——密集单
// 类型带（数百行 text_delta）不再把白名单帧挤出窗口。依赖方向：repo 不 import 本包
// （architecture-policy repo-no-upward 禁数据层上溯编排层），kind 集合由调用方搬运。
func ReportFrameKinds() []string {
	out := make([]string, len(reportFrameKinds))
	copy(out, reportFrameKinds)
	return out
}

// AllowExtAPIFrame extapi 帧闸（批C2 消费面，本批先落单源）：报告四帧恒放行
// （复用 AllowReportFrame）；text_delta 仅非 reportOnly 形态放行；其余一概拦下。
//
// 过滤时机口径（评审 I-1，批740 清偿主 API 侧）：extapi 侧过滤发生在**取页后**
// （回放循环 500/页翻页取尽，不是单窗语义）——密集单类型带不会造成「窗内零
// 白名单帧」的假放尽，等价于全量拉取后内存过滤，extapi replayMaxFrames=20000
// 防御上限兜底。主 API JSON 回填两路的取页后过滤已于批740 升级为 repo 级
// WHERE type IN 下推（ReportFrameKinds → repo kinds 参数），窗式假放尽根除；
// 新窗式消费方不得再沿用取页后过滤，须经 ReportFrameKinds 下推。
func AllowExtAPIFrame(eventType string, reportOnly bool) bool {
	if AllowReportFrame(eventType) {
		return true
	}
	return !reportOnly && eventType == eventbus.EventTextDelta
}
