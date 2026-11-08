// admission.go — 入口准入台账（批次五百二十五，方案 §3.2）。
//
// 为什么落一张表而不是只打日志：入口准入回答的是**两个相反方向**的问题——
// 「现在拦掉了什么」与「放开会接哪些活」。前者要在 enforce 档可数，后者要在
// observe 档可数；两者若只进日志，就只能靠人翻文本，而文本判定的失效形态本仓
// 已记录过多次（改一个字就静默失效）。
//
// 三个刻意的设计：
//
//	would_accept 与 disposition 是两个字段，但 would_accept **由处置档推出**
//	（而不是另算一套判定）——本仓「两处判定必漂」的形态在授权面同样成立：
//	若复盘口径与拦截口径各写一份，数字迟早对不上，而对不上时没人知道该信哪个。
//
//	原因码是**枚举**不是文案（reason_code）。文案会改，码不会；消费方按码分桶。
//
//	session_id 由闸在会话建成后回填（observe 档不回填：它不产生会话）。这一列是
//	台账与真实业务之间的唯一连接点——没有它，台账只能回答「判成什么」，回答不了
//	「这条判定最后落到哪个会话」，而后者才是排障时要看的东西。
package model

import "time"

// AdmissionLog 一次入站判定。写入方**只有** internal/intake.Gate（闸是唯一写入口）；
// 读方是诊断包 admission 段（只读不重算）。
type AdmissionLog struct {
	ID uint64 `gorm:"primaryKey"`

	// Source 入站来源（IM 通道 id / 告警源 / 工单源……），取值由入口自报。
	Source string `gorm:"size:64;index"`
	// Scope 接收作用域（admission.Scope 的字面量：im_group / jira_project / …）。
	Scope string `gorm:"size:64;index"`
	// Actor 触发者标识；空 = 该来源无发送者（CI 回执 / 告警 webhook / 定时任务）。
	Actor string `gorm:"size:128;index"`

	// 事实面三格（判定输入，落账理由：复现一次判定只需要这三格 + 矩阵版本）。
	Addressed   bool
	Allowlisted bool
	IsBot       bool `gorm:"column:is_bot"`

	// Cell 命中的准入表格子；Disposition 处置档；WouldAccept 判定为正。
	// 按格子分桶（而不是只看最终处置）是复盘需要的：同一处置可能来自不同格子，
	// 而「该不该改哪一格」只能从格子分布看出来。
	Cell        string `gorm:"size:32"`
	Disposition string `gorm:"size:16;index"`
	WouldAccept bool   `gorm:"index"`
	// ReasonCode 原因码（admission.Reason 的字面量；枚举而非文案）。
	ReasonCode string `gorm:"size:64;index"`
	// PolicyVersion 判定时生效的授权策略版本（判定时取，不是装配时拷贝）。
	PolicyVersion string `gorm:"size:32;index"`
	// SessionID 该入站最终落到的会话（会话建成后回填；未接单/observe 档为空）。
	SessionID string `gorm:"size:64;index"`

	CreatedAt time.Time `gorm:"index"`
}

// TableName 表名单源（与 bq_ 前缀族一致）。
func (AdmissionLog) TableName() string { return "bq_admission" }
