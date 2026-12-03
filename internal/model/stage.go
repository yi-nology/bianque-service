// stage.go — 人话阶段单源（批次五百一十三）。
//
// 为什么需要这一层：本仓有 5 套并行状态枚举（bq_session.status 7 值 /
// bq_session_input.status 4 值 / bq_session_target.status 4 值 /
// bq_ticket.status 3 值 / bq_approval.status 5 值），面板与通知各自翻译。
// 「同一个会话在页面上该显示什么」因此没有单一真相：改一处状态语义要在 5 处同步，
// 漏一处就是静默不一致（与本仓已记录的假红/空错误串同族）。
//
// 本文件的判据面是**推导**而不是新增列：Stage 由既有列实时算出，不落库、不引入
// 第二个写者。写侧仍然只有原本那 5 套枚举（与 status.go 的「值即 DB 列历史字面量，
// 只增不改」纪律一致）。
//
// 三条纪律（由 stage_test.go 钉住）：
//
//	穷尽 —— 每个既有会话状态都必须落到某个阶段（不允许「算不出来」）；
//	可达 —— 每个阶段常量都必须至少被一种输入产出（防装饰常量）；
//	有序 —— 命中顺序即优先级，且不依赖 map 遍历（确定性）。
package model

// Stage 人在面板与通知里看到的阶段。取值是**给人看的分类**，不是 DB 列——
// 不要把它写回 bq_session.status。
type Stage string

const (
	// StageNeedsInput 排队输入投递失败：人的话没送达，重试或换通道前不该再谈进度。
	StageNeedsInput Stage = "needs_input"
	// StageNeedsAnswer 有等待人回答的问题（ask_user 提问卡 / 目标反问待确认）。
	StageNeedsAnswer Stage = "needs_answer"
	// StageNeedsApproval 有 pending 审批单（变更审批 / 执行凭据待批）。
	StageNeedsApproval Stage = "needs_approval"
	// StageNeedsReview 产出已就绪或存疑成功（NeedsReview），等人决策（合并/采纳/复核）。
	StageNeedsReview Stage = "needs_review"
	// StageBlocked 最新报告受阻且此后无人消息：等的是外部条件，不是人。
	StageBlocked Stage = "blocked"
	// StageQueued 已进系统但尚未被认领执行（含 created 与排队输入在等）。
	StageQueued Stage = "queued"
	// StageRunning 正在执行。
	StageRunning Stage = "running"
	// StageDone 已终态且无存疑。
	StageDone Stage = "done"
)

// AllStages 阶段全集（顺序 = 给人看的排列，不承载优先级语义；优先级在 StageOf 内）。
func AllStages() []Stage {
	return []Stage{
		StageNeedsInput, StageNeedsAnswer, StageNeedsApproval, StageNeedsReview,
		StageBlocked, StageQueued, StageRunning, StageDone,
	}
}

// StageInput 阶段推导的输入面（纯数据；由调用方从既有列填充，本函数不读库）。
//
// 每个字段都对应一个**已经存在**的事实来源，不新增状态：
//   - Status              bq_session.status
//   - InputDeliveryFailed 排队输入终态 discarded（投递失败；SessionInput.Status 的
//     枚举里没有 failed，更正批次五百二十——原注释写「failed/discarded」是漂移）
//   - PendingQuestion     bq_session.pending_question（非空=目标反问待确认）
//   - PendingApproval     bq_approval 存在 status=pending 的行
//   - ReportReady         最新环节报告 ready（待人评审）
//   - ReportBlocked       最新环节报告 blocked / failed 且此后无人消息
//   - NeedsReview         bq_session.needs_review（成功但存疑）
//   - Queued              未被认领 / 排队输入在等
type StageInput struct {
	Status              string
	InputDeliveryFailed bool
	PendingQuestion     string
	PendingApproval     bool
	ReportReady         bool
	ReportBlocked       bool
	NeedsReview         bool
	Queued              bool
}

// StageOf 推导人话阶段。命中顺序即优先级，理由逐条写在下面。
func StageOf(in StageInput) Stage {
	// ① 产出面优先于一切：已就绪待人评审、或「成功但存疑」，都必须停在待评审。
	//    这一条压过终态判定——NeedsReview 的会话状态就是 succeeded，若先判终态，
	//    最需要人看的那一类会被面板算成 done（批次八十四「验证低置信 / 存在
	//    failed 环节」判据的语义正是「成功但要人看」）。
	if in.NeedsReview || in.ReportReady {
		return StageNeedsReview
	}
	// ② 已终态且不存疑：结束。放在「等人」之前——终态行上的挂起标志都是历史残留
	//    （审批已被取消/过期、提问已超窗），让它继续占「待审批」是假忙碌。
	if IsSessionTerminal(in.Status) {
		return StageDone
	}
	// ③ 输入没送达：唯一「人以为说了、系统没收到」的形态，最该显眼。
	if in.InputDeliveryFailed {
		return StageNeedsInput
	}
	// ④ 提问优先于审批：没有答案，批了也跑不下去。
	if in.PendingQuestion != "" {
		return StageNeedsAnswer
	}
	if in.PendingApproval {
		return StageNeedsApproval
	}
	// ⑤ 受阻比排队更具体：同一时刻两者都可能成立，报「在等外部条件」比「排队中」有用。
	if in.ReportBlocked {
		return StageBlocked
	}
	// ⑥ 空状态不宣称在执行：没有会话或坏数据一律按排队处理（保守方向）。
	if in.Queued || in.Status == SessionCreated || in.Status == "" {
		return StageQueued
	}
	return StageRunning
}
