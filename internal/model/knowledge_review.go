// 知识文档审核流（M5-D）：候选 → 待审核 → 已写回/驳回。
//
// 与既有直写（CreateKnowledgeDoc，admin/团队长）并存：审核流是**慢通道**——
// 专家/飞轮产出的知识先入候选队列，人工批准后才落盘并索引；驳回只留审计，
// 不触碰知识目录。与 kbgroup 的关系：审核对象就是知识文档本身（路径/内容），
// 批准后仍走既有「写盘 + indexFiles」通道，不另造存储与检索路径。
package model

import "time"

const (
	ReviewPending  = "pending"
	ReviewApproved = "approved"
	ReviewRejected = "rejected"
)

type KnowledgeReview struct {
	ID uint64 `json:"id"`
	// DocPath 相对知识根目录的目标路径（如 cases/<case>.md / teams/<slug>/cases/<case>.md）。
	DocPath string `gorm:"column:doc_path;size:512;index" json:"doc_path"`
	Title   string `gorm:"size:256" json:"title"`
	// Content 待写回的文档全文（批准时原样落盘）。
	Content     string    `gorm:"type:text" json:"content"`
	Status      string    `gorm:"size:16;index" json:"status"` // pending|approved|rejected
	SubmittedBy string    `gorm:"column:submitted_by;size:64;index" json:"submitted_by"`
	ReviewedBy  string    `gorm:"column:reviewed_by;size:64" json:"reviewed_by,omitempty"`
	Note        string    `gorm:"size:1024" json:"note,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (KnowledgeReview) TableName() string { return "bq_knowledge_review" }
