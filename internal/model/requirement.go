// 需求域（M1b，spec 2026-12-02-loopforge-full-lifecycle §4.1）：
// LoopForge Requirement 语义的运维诊断改译。表 bq_requirement。
//
// 状态机（LoopForge 源码对读订正后定型，见 m0-verdicts §2 #8）：
//   - status = **工作流态**（人工/系统按事件推进，非 run 态照搬）：
//     open(待处理) → in_progress(处理中) → done(已闭环) | cancelled(已取消) / failed(失败关闭)
//   - delivery_state = **交付判定独立维度**（报告产出且处置建议确认，或工单回写完成）：
//     ”(未交付) / delivered(已交付) / reopened(交付后复发——done 后挂新会话即复发)
//   - 运行态（running/awaiting_approval/pending_clarify）**不落表**——看板/列表视图
//     从关联会话（sessions.requirement_id 反查）派生， LoopForge 同构（运行态由 run 推导）
package model

import (
	"time"
)

// Requirement 需求行（表 bq_requirement）。
//
// FK 方向（spec 二轮审计 B5 翻转）：sessions 挂 requirement_id（可空），
// 需求天然拥有会话历史；需求可跨多会话（重开/续诊），会话可关联/更换/解除。
type Requirement struct {
	ID       uint   `gorm:"primaryKey" json:"id"`
	Title    string `gorm:"size:256" json:"title"`
	Priority string `gorm:"size:16;index" json:"priority"` // low | medium | high | urgent（缺省 medium）
	// Owner 责任人（username；空=未指派）。
	Owner string `gorm:"size:64;index" json:"owner,omitempty"`
	// Status 工作流态（open/in_progress/done/cancelled/failed；见包注释状态机）。
	Status string `gorm:"size:16;index" json:"status"`
	// DeliveryState 交付判定独立维度（''/delivered/reopened；见包注释）。
	DeliveryState string `gorm:"size:16;default:''" json:"delivery_state,omitempty"`
	// SourceType 来源通道（webhook|ticket|im|manual）。manual=Web 手动创建。
	SourceType string `gorm:"size:16;index" json:"source_type"`
	// SourceRef 来源事件身份（自动来源幂等键；manual 恒空）：
	//   webhook = "wh:<源名>:<sha256(input) 前16hex>"（同文重投=同事件，去重命中）
	//   ticket  = "ticket:<系统>:<工单ID>:<事件ID>"
	//   im      = "im:<通道>:<消息ID>"
	SourceRef string `gorm:"size:128;index" json:"source_ref,omitempty"`
	// Creator 行归属者（operator sub / 机器身份 alerts:webhook / im:<kind> / ticket:<slug>）。
	// gormx/tenant 强制谓词列——本表自动受 creator 隔离罩（tenant_scope.go 覆盖表清单）。
	Creator string `gorm:"size:64" json:"creator,omitempty"`
	// TeamID 团队作用域（空=个人需求，仅创建者+admin 可见；挂团=成员可见）。
	// 可见性形状=creator OR 团队成员（tenantpolicy ShapeOwnerOrTeam，无分享豁免——
	// 需求无分享语义）。
	TeamID string `gorm:"size:32;index" json:"team_id,omitempty"`
	// ChainSlug 绑定的工作流模板（M4 模板市场 / 新需求自动派发 LOOP，spec §6.3）：
	// 创建时选择即自动派发一次；空=未绑定。存 slug（用户句柄；自定义链 id 是短码）。
	// 派发产生的会话经 sessions.requirement_id 回链（运行态仍由会话派生，不落表）。
	ChainSlug string `gorm:"size:128;index" json:"chain_slug,omitempty"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (Requirement) TableName() string { return "bq_requirement" }

// 需求工作流态词表（闭集；前端词表镜像由 ts-gen 契约注释钉）。
const (
	ReqStatusOpen       = "open"
	ReqStatusInProgress = "in_progress"
	ReqStatusDone       = "done"
	ReqStatusCancelled  = "cancelled"
	ReqStatusFailed     = "failed"
)

// 需求交付态词表（独立维度；done 判定=delivery_state=delivered 的口径成文面）。
const (
	ReqDeliveryDelivered = "delivered"
	ReqDeliveryReopened  = "reopened"
)

// 需求来源通道词表（闭集；partial unique index 只约束非 manual 来源）。
const (
	ReqSourceWebhook = "webhook"
	ReqSourceTicket  = "ticket"
	ReqSourceIM      = "im"
	ReqSourceManual  = "manual"
)

// 需求优先级词表（闭集；缺省 medium）。
const (
	ReqPriorityLow    = "low"
	ReqPriorityMedium = "medium"
	ReqPriorityHigh   = "high"
	ReqPriorityUrgent = "urgent"
)

// ValidReqStatus/ValidReqPriority/ValidReqSource 词表守卫（服务层创建/更新入口用）。
func ValidReqStatus(s string) bool {
	switch s {
	case ReqStatusOpen, ReqStatusInProgress, ReqStatusDone, ReqStatusCancelled, ReqStatusFailed:
		return true
	}
	return false
}

func ValidReqPriority(p string) bool {
	switch p {
	case ReqPriorityLow, ReqPriorityMedium, ReqPriorityHigh, ReqPriorityUrgent:
		return true
	}
	return false
}

func ValidReqSource(s string) bool {
	switch s {
	case ReqSourceWebhook, ReqSourceTicket, ReqSourceIM, ReqSourceManual:
		return true
	}
	return false
}
