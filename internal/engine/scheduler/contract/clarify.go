package contract

// 澄清面（clarify 簇）的跨簇契约。
//
// 澄清簇回答「这一轮该问什么、该怎么问、答案怎么衔接」——术语标准化反问、目标/自主
// 澄清、元问题、寒暄、会话模式、督导续跑，加总入口 RouteInput。
//
// 为什么单独一个接口文件（而不是塞进 iface.go）：本文件是**消费者侧声明**的两组窄接口
// ——澄清面（编排面/治理闭环面消费）与目标面（澄清面消费）。两组都是「窄接口随真实
// 调用面收敛」的实例：目标面只暴露澄清簇真正用到的 5 个方法，不把目标簇整体搬进契约。

import (
	"context"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// Clarifier 澄清面窄接口：编排面（路由决策段 + 模式短路 + 督导续跑）消费。
//
// 方法集按**真实跨簇调用面**收敛——不是「把整个 clarifier 搬过来」：
//   - RouteInput：路由决策总入口（编排面 handle.go 调）；
//   - ModeDecision：会话模式分诊（quick/deep/general/explore 直派）；
//   - MetaQuestionDecision / ChitchatDecision：pre-mode 两面短路（判定次序即正确性）；
//   - SupervisorDecide：开放型会话的续跑调度员决策。
//
// 簇内私有面（术语反问改写、目标反问状态机、记忆先读、寒暄词面…）**不进接口**——
// 它们没有跨簇调用者，进了就是接口膨胀。
type Clarifier interface {
	// RouteInput 路由决策段：澄清衔接 → 目标面 → 标准化反问 → 自主消解 → 记忆先读 →
	// 粘性锚点回写 → 路由事件留痕 → 标准化/调度上下文/评估口径注记注入。
	// 返回（注入注记后的）flowInput 与本轮决策。
	RouteInput(ctx context.Context, db *gorm.DB, sess *model.Session,
		input, history, flowInput string) (string, Decision)
	// ModeDecision 会话模式分诊（零值决策=回落既有路由）。
	ModeDecision(sess *model.Session) Decision
	// MetaQuestionDecision 平台元问题短路（身份/模型/配置类问句零环节直答）。
	MetaQuestionDecision(input string) Decision
	// ChitchatDecision 寒暄客套短路（问候/感谢/道别/玩笑零环节直答）。
	ChitchatDecision(input string) Decision
	// SupervisorDecide 督导续跑决策（continue/reassign/escalate/finish；失败 fail-open）。
	SupervisorDecide(ctx context.Context, sess *model.Session,
		tgt *model.SessionTarget, finalReport string) SupervisorDecision
}

// SupervisorDecision 调度员决策（四选一）：动作、改派目标、理由。
//
// 为什么进契约包：产它在澄清簇、用它在治理闭环簇（目标续跑面）——跨包传递的类型必须
// 住在契约包，否则产方与用方互相 import。
type SupervisorDecision struct {
	Action string // continue | reassign | escalate | finish
	Target string // reassign 时的目标专家 slug
	Reason string
}

// TargetResolver 目标面窄接口（目标簇产出，澄清簇消费）。
//
// 方法集只含澄清簇真正用到的 5 个方法：目标反问发起/迁移、目标反问回答消解、
// none-scope 判定、逃逸轮错域判定。目标簇其余能力（端点应用、K8s 流程等）留在目标簇。
type TargetResolver interface {
	// MaybeTargetClarify 待确认会话的目标反问（命中即改写为 clarify 决策）。
	MaybeTargetClarify(ctx context.Context, db *gorm.DB, dec *Decision,
		sess *model.Session, input, lower string) bool
	// MaybeTargetMigrate 已定目标会话的多轮迁移。
	MaybeTargetMigrate(ctx context.Context, db *gorm.DB, dec *Decision,
		sess *model.Session, lower, history string)
	// ResolveTargetStep 目标反问的回答消解（返回澄清步骤或已消解）。
	ResolveTargetStep(ctx context.Context, db *gorm.DB, sess *model.Session,
		state, answer, lower, orig, wp string) TargetStep
	// NoneScopeTarget 该落点是否为无目标域（none-scope）的外部系统专家。
	NoneScopeTarget(target string) bool
	// TargetEscapeMistarget 逃逸轮的新落点是否错域（应恢复原落点）。
	TargetEscapeMistarget(newTarget, orig string) bool
}
