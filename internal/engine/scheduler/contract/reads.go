package contract

import (
	"gorm.io/gorm"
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

// PressureMonitor 压力计窄接口（编排面消费：窗口读数 + 上下文压力事件）。
//
// 为什么是接口而不是直接用 pressure 包的具体类型：压力面是独立簇，编排面只该问
// 「这一轮的窗口压力多大」「要不要发上下文压力告警」这两个问题。
type PressureMonitor interface {
	// MeasurePressure 估算本轮窗口压力（锚定真值 + 启发式取大）。
	MeasurePressure(db *gorm.DB, sessionID string, segs map[string]int, routeWindow int) PressureSnapshot
	// PubContextPressure 发布上下文压力事件（窗口占比过高的告警面）。
	PubContextPressure(sessionID, caseID string, stepID *uint64, agent string, p PressureSnapshot)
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
