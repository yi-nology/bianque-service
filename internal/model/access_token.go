// AccessToken 个人访问密钥（0.14.0，对齐 LoopForge「访问密钥」）：
// 用户在控制台自助创建、撤销，密钥明文**只在创建响应出现一次**，库内仅存 sha256。
//
// 用途：外部脚本/IDE 集成以 `Authorization: Bearer bqpat_…` 调用平台 API
// （按持有人的当前角色过同一套权限矩阵）。密钥不参与登录态代次之外的主体语义：
//   - 撤销即 401（revoked_at 非空）；
//   - 到期即 401（expires_at 已过）；
//   - 持有人改密/停用触发 token_epoch 递增 ⇒ 存量密钥一并作废（与 JWT 同纪律）；
//   - 密钥不能管理密钥：`/api/v1/access/tokens` 只认登录态 JWT（见 handler）。
package model

import "time"

// AccessToken 个人访问密钥行（表 bq_access_token）。
type AccessToken struct {
	ID uint64 `gorm:"primaryKey" json:"id"`
	// Name 用户可读备注（「CI 脚本」「Cursor」等；≤64 字）。
	Name string `gorm:"size:64;not null" json:"name"`
	// Prefix 明文前缀（bqpat_ + 6 位），列表展示用；不构成可猜凭据。
	Prefix string `gorm:"size:16;not null" json:"prefix"`
	// TokenHash 明文 sha256 hex（唯一；明文不落库、不回读）。
	TokenHash string `gorm:"size:64;not null;uniqueIndex" json:"-"`
	// Username 持有人（登录名；鉴权时按当前 DB 角色解析，权限变更即时生效）。
	Username string `gorm:"size:64;not null;index" json:"username"`
	// TokenEpoch 创建时的账号令牌代次（改密/停用后旧密钥作废，与 JWT 同判据）。
	TokenEpoch int64 `gorm:"not null;default:0" json:"-"`
	// ExpiresAt 到期时刻（必填；最长 365 天，创建时给定）。
	ExpiresAt time.Time `gorm:"not null;index" json:"expires_at"`
	// LastUsedAt 最近一次鉴权成功时刻（节流回写；nil=从未使用）。
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	// RevokedAt 撤销时刻（nil=有效）。
	RevokedAt *time.Time `gorm:"index" json:"revoked_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

// TableName 表名（bq_ 前缀单源）。
func (AccessToken) TableName() string { return "bq_access_token" }
