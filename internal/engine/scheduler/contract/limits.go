package contract

import "github.com/yi-nology/goagent-kernel/statemachine"

// 环节状态无类型别名（单一事实源 engine/statemachine.StepStatus；批次二十八把
// 裸字面量收敛于此，statemachine import 无需铺开到每个文件）。
//
// 词表进契约包的理由：环节状态被编排、队列、恢复、收尾四个簇共同读写——
// 放任何一簇都会让另外三个反向依赖它。
const (
	StepCreated         = statemachine.StatusCreated
	StepRunning         = statemachine.StatusRunning
	StepWaitingApproval = statemachine.StatusWaitingApproval
	StepApproved        = statemachine.StatusApproved
	StepRejected        = statemachine.StatusRejected
	StepExpired         = statemachine.StatusExpired
	StepSucceeded       = statemachine.StatusSucceeded
	StepFailed          = statemachine.StatusFailed
	StepInterrupted     = statemachine.StatusInterrupted
	StepSkipped         = statemachine.StatusSkipped
	StepCancelled       = statemachine.StatusCancelled
)

// 截断链单源（spec 2026-09-21-conversation-uplift P3-3）：此前八处截断阈值散落在
// scheduler.go/dialogue.go/steer.go/steps.go 各文件字面量，同一思考链在不同视图被不同
// 阈值截成不同样子且无口径文档。收敛于此统一命名；调整任一阈值时须同步核对消费方
// （对话历史槽、事件载荷、收尾报告）的体量配比。
const (
	// CapReasoning 思考/中间答复的单条落库上限（字符）。此前 2000 常把关键推理链掐掉；
	// 16K 覆盖绝大多数单轮 thinking，控制 bq_event 与 SSE 回放帧体积（spec 2026-09-09 决策 1）。
	CapReasoning = 16000
	// CapToolArgs tool_call 事件参数摘要上限。
	CapToolArgs = 500
	// CapToolResult tool_result 事件结果摘要上限。
	CapToolResult = 2000
	// CapUserInputEvent user_input 事件文本上限（时间线气泡 + 对话历史数据源）。
	CapUserInputEvent = 2000
	// 对话历史（dialogueHistory）：近 N 条用户输入（单条截断）+ 上一轮结论截断。
	CapHistoryTurns  = 8
	CapHistoryTurn   = 300
	CapHistoryReport = 1600
	// 接管收尾报告（steeredReport）：单环节摘要 + 全文。
	CapSteerStepSummary = 150
	CapSteerReport      = 1200
	// 目标核验输入的最终报告截断（goal.go；控制验证器 token 成本）。
	CapVerifyReport = 4000
	// 被中断环节清单的单条明细截断（interruptedStepsNote）。
	CapInterruptedDetail = 120
	// 被中断环节的工具产出抢救（批次一百三十三追加）：单条产出片段截断与每环节
	// 展示条数（超出取末尾 N 条；全文仍在 bq_event 时间线）。
	CapInterruptedTool  = 160
	MaxInterruptedTools = 3
	// 跨轮压缩面（批次三十六，compact.go）：摘要与近轮结论原文的单条上限。摘要压到
	// 1200 字与接管报告同档；结论原文按对话历史结论槽口径截断。
	CapCompactSummary = 1200
	CapCompactPending = CapHistoryReport
	// 压缩面工具发现槽（批次二百八十六，roundToolFindings）：折叠摘要输入里「本轮
	// 工具关键发现」的单条截断与条数上限——异常片段确定性精选进摘要材料（全文仍
	// 在 bq_event 时间线；这是精选不是搬运，条数×截断双向钳制摘要环节自身 token）。
	CapToolFinding  = 300
	MaxToolFindings = 8
	// 请求存档单段截断（批次二百八十六，request_snapshot）：system/query 各段入库
	// 上限——正常装配远低于此，钳的是病态膨胀（技能全文/超长历史）防单行炸库。
	CapSnapshotSeg = 65536
)
