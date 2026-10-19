// 凭证域：AES-256-GCM 信封密文落库；明文永不进本表，也不回 API。
package model

import (
	"time"
)

type Credential struct {
	ID         uint   `gorm:"primaryKey" json:"id"`
	Name       string `gorm:"size:64;uniqueIndex" json:"name"` // 实例名（=SSH 别名，spec §6.5）
	Type       string `gorm:"size:32;index" json:"type"`       // ssh / kubeconfig / ...
	PayloadEnc string `gorm:"type:text" json:"-"`              // base64(nonce||ct||tag)，任何响应不序列化
	Masked     string `gorm:"type:text" json:"masked"`         // 掩码视图 JSON（写入时随算随存）
	Labels     string `gorm:"size:512" json:"labels"`          // JSON []string，v1 仅展示
	// Scope 作用域三档（批次九十四，G2b；对齐 CubePlex）：global（缺省，现状全见）|
	// team（TeamID 成员+admin 可见）| user（Creator 本人+admin 可见）。使用面闸
	// （批次二百四十一）：http_query 按会话归属校验（CredentialUsageAllowed 单源，
	// global 恒放行=存量零感知）；staging 进程级装配无身份维度仍不设闸（静态引用面
	// 由入口资产的团队守卫间接约束）。
	Scope          string     `gorm:"size:8;default:global" json:"scope,omitempty"`
	TeamID         string     `gorm:"size:32;index" json:"team_id,omitempty"`
	Creator        string     `gorm:"size:64" json:"creator,omitempty"`
	Enabled        bool       `json:"enabled"`
	LastTestAt     *time.Time `json:"last_test_at"`
	LastTestOK     *bool      `json:"last_test_ok"`
	LastTestReason string     `gorm:"size:512" json:"last_test_reason"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

func (Credential) TableName() string { return "bq_credential" }

// 凭证作用域三档（批次九十四，G2b；对齐 CubePlex org/workspace/user 作用域）。
const (
	CredentialScopeGlobal = "global" // 缺省：现状全见（存量行空串同义）
	CredentialScopeTeam   = "team"   // TeamID 成员+admin 可见
	CredentialScopeUser   = "user"   // Creator 本人+admin 可见
)

// EvalSet 评测案例集（批次九十七，G5；golden 评测在线化）：cases_json 自包含
// （[{id,entry,host,input,expect_routes[]}]，与 scripts/eval-golden/cases.tsv 同信息面）。
// 表 bq_eval_set。
