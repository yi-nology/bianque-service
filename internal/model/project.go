package model

import "time"

// Project 项目空间（0.23 LoopForge Project 对齐 MVP）：
// 会话归属的项目维度（工作台顶部切换器 + 会话列表切片）。
//
// 作用域：creator=归属者；TeamID 非空=团队共享（团队成员可见）；空=个人项目。
// 删除项目只解绑会话（project_id 置空），不删会话/运行记录。
type Project struct {
	ID          string    `gorm:"size:32;primaryKey" json:"id"`
	Name        string    `gorm:"size:64;not null" json:"name"`
	Description string    `gorm:"size:256" json:"description,omitempty"`
	Color       string    `gorm:"size:16" json:"color,omitempty"`
	Creator     string    `gorm:"size:64;index" json:"creator,omitempty"`
	TeamID      string    `gorm:"size:32;index" json:"team_id,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (Project) TableName() string { return "bq_project" }
