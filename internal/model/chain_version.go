// 工作流版本面（M4-A，spec 2026-12-02-loopforge-full-lifecycle §6.1）：
// 链模板的修订/发布/回滚与漂移检测。
//
// 关系（向后兼容关键）：
//   - bq_chain_template.Spec 仍是**运行时唯一读取面**（引擎/快照/运行中会话不变）；
//   - bq_chain_revision 是**历史与发布状态面**：草稿保存只写修订行，不碰 template.Spec；
//     发布/回滚把目标修订的 spec 原子写回 template.Spec（并记 published_rev/live_hash）。
//   - 漂移 = template.Spec 的当前哈希 ≠ 已发布修订的哈希（legacy Update 直改或 DB 手改都会
//     显形，不静默）。
package model

import "time"

// ChainRevisionState* 修订状态词表。
const (
	ChainRevDraft     = "draft"     // 草稿（保存后未发布）
	ChainRevPublished = "published" // 当前发布（同链至多一条）
	ChainRevArchived  = "archived"  // 历史发布（被新发布/回滚取代）
)

// ChainRevision 一条修订（表 bq_chain_revision）：链内 rev 单调递增、内容哈希去重。
type ChainRevision struct {
	ID      uint64 `gorm:"primaryKey" json:"id"`
	ChainID string `gorm:"size:32;not null;index:idx_chain_rev,unique" json:"chain_id"`
	Rev     int    `gorm:"not null;index:idx_chain_rev,unique" json:"rev"`
	// Spec 修订内容（agents.ChainDef JSON/YAML 字节，原样保存）。
	Spec []byte `gorm:"type:text" json:"spec"`
	// Hash spec 的 sha256（幂等保存/漂移检测单源）。
	Hash string `gorm:"size:64;not null;index" json:"hash"`
	// State draft|published|archived（同链至多一条 published，由 service 条件更新保证）。
	State string `gorm:"size:16;not null;default:draft" json:"state"`
	// Note 修订说明（编辑器填写；可空）。
	Note      string    `gorm:"size:512" json:"note,omitempty"`
	CreatedBy string    `gorm:"size:64" json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

func (ChainRevision) TableName() string { return "bq_chain_revision" }
