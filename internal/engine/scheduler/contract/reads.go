package contract

import (
	"github.com/yi-nology/goagent-kernel/protocol"
)

// 跨簇共享的**读数/结果载体**（不进接口、但跨包传递的类型）。
//
// 与 iface.go 的区别：接口是「能力」，这里是「能力的结果」——
// 产它的簇与用它的簇是两个包，故类型必须住在契约包（否则产方与用方互相 import）。

// PressureSnapshot 一次请求压力读数（context_composition 载荷与折叠闸共用）。
type PressureSnapshot struct {
	// Tokens 请求压力估算（锚定真值与当前启发式取大）。
	Tokens int
	// Window 窗口口径（≤0=压力面关闭，其余字段无意义）。
	Window int
	// Pct Tokens/Window（0~1+；Window 关闭时恒 0）。
	Pct float64
	// Baseline 主导基线：usage=锚定真值主导 / estimated=启发式主导。
	Baseline string
	// Source 窗口来源（批三百零二）：route=路由实窗口 / conf=平台回落值。
	Source string
}

// TargetStep 目标反问的回答消解结果（目标簇产出，澄清簇消费）。
type TargetStep struct {
	Resolved bool
	Ask      bool
	Pending  string
	Question string
	Options  []ClarifyOption
	Note     string
}

// RecoveryOutcome 后验校验的产出（证据 + 是否降级 + 说明）。
//
// 跨簇共享类型：治理闭环簇消费它（决定「已验证」还是「降级放行」）。
type RecoveryOutcome struct {
	Evidence []protocol.Evidence
	Degraded bool
	Notes    []string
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
