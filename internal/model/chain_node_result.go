// 链节点产物持久面（M3-C2 节点级重跑的地基）。
//
// 为什么另立一表而不复用 bq_chain_resume：续跑锚点是**崩溃窗口**的进度行，链成功
// 收尾即删（flow.clearChainResume）；节点重跑要的是**已完成链**的节点产物，生命周期
// 与锚点相反（成功后仍要留存）。两者同表会让「成功即删」与「重跑要读」互相打架。
//
// 作用域：会话内一节点一行（node_id 覆盖写，每次重跑用新产物覆盖旧值）。
// 与 GDPR：会话衍生数据，随 bq_session 删除级联（repo_userdata 登记）。
package model

import "time"

type ChainNodeResult struct {
	SessionID string `gorm:"column:session_id;size:64;primaryKey" json:"session_id"`
	NodeID    string `gorm:"column:node_id;size:128;primaryKey" json:"node_id"`
	ChainSlug string `gorm:"column:chain_slug;size:128" json:"chain_slug"`
	// Ref 续跑凭据（专家 slug / 工具引用）——与 bq_chain_resume 的 path+ref 双比对同源。
	Ref string `gorm:"column:ref;size:128" json:"ref"`
	// Report protocol.Report JSON（节点产出；重跑复用 Skip 节点时原样回灌锚点）。
	Report    string    `gorm:"column:report;type:text" json:"report"`
	Status    string    `gorm:"column:status;size:32" json:"status"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (ChainNodeResult) TableName() string { return "bq_chain_node_result" }
