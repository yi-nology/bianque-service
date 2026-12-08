package model

import "time"

// UserPref 助手个人偏好（0.20 LoopForge「AI 助手偏好」对齐）：
// 只承载**新会话缺省值**，不改变已有会话；显式请求永远压过偏好。
//
// 表按 username 主键（登录身份），不是 creator 隔离面——一行只属于一个人，
// 读面由服务层按当前登录身份取，永不跨用户查询。
type UserPref struct {
	// Username 登录身份（主键；同一身份一行）。
	Username string `gorm:"size:64;primaryKey" json:"username"`
	// CustomRules 自定义规则（≤2000 字，与会话设定同限长）：新会话创建时若未显式
	// 填写会话设定，则预填为会话级 CustomInstruction（会话内仍可改）。
	CustomRules string `gorm:"type:text" json:"custom_rules,omitempty"`
	// Thinking 新会话思考档（''|auto|on|off；空=平台缺省 auto）。
	Thinking string `gorm:"size:8" json:"thinking,omitempty"`
	// PolicyMode 新会话执行策略档（''|confirm|auto|plan|full；空=平台缺省 confirm）。
	// 仍经 admitSessionPolicy 同一道闸（审批分离开启时 auto/full 照旧被钳）。
	PolicyMode string    `gorm:"size:16" json:"policy_mode,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (UserPref) TableName() string { return "bq_user_pref" }
