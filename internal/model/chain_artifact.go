// 链产物声明（M4-D 依赖门）：会话内一键一行。
//
// 与 bq_artifact 的分工：bq_artifact 是**有内容的产物实体**（工具/报告登记，带版本
// 与下载）；本表是**节点间协调用的声明键**——execute 的命令产物引擎无法核实内容，
// 只能记录「某节点声明产出了某键」。依赖门判定取两源并集（声明 ∪ 会话产物标题）。
package model

import "time"

type ChainArtifactDecl struct {
	SessionID string    `gorm:"column:session_id;size:64;primaryKey" json:"session_id"`
	Key       string    `gorm:"column:key;size:128;primaryKey" json:"key"`
	NodeID    string    `gorm:"column:node_id;size:128" json:"node_id"`
	CreatedAt time.Time `json:"created_at"`
}

func (ChainArtifactDecl) TableName() string { return "bq_chain_artifact_decl" }
