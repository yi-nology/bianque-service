package model

import "time"

// OidcFlow OIDC 登录流转态（state → nonce/PKCE verifier/收编锚点）的**跨副本载体**。
//
// 为什么落库（批次五百八十二）：上游 gopkg v0.3.0 的 `oidc.StateStore` 才把「flow
// state 存哪」做成注入点（gopkg#29，本仓提的）；此前 gopkg/oidc 只给进程内 map，
// 多副本下「A 副本发起的登录、回调落到 B 副本」恒判 ErrFlowInvalid（`internal/auth/
// oidc.go` 头注把这条列为 Phase③ 待办）。本表就是那个待办的落点。
//
// 字段全部可原样序列化（上游 Flow 的镜像）：**Verifier 是 PKCE 机密**，DB 侧应按
// 凭据处理（备份/导出面勿外泄）；State 是单次消费键（Take 即删）。
type OidcFlow struct {
	// State OIDC state（单次消费键，主键）。
	State string `gorm:"primaryKey;size:64"`
	// Nonce id_token 的 nonce 对账值。
	Nonce string `gorm:"size:128"`
	// Verifier PKCE code_verifier（机密：勿进日志/导出面）。
	Verifier string `gorm:"size:128"`
	// Anchor 匿名期会话收编锚点（本仓的 clientID 语义，原样往返）。
	Anchor string `gorm:"size:128"`
	// CreatedAt 上游 Flow.CreatedAt（登录发起时刻）。
	CreatedAt time.Time
	// ExpiresAt 过期时刻（Save 时 = now + ttl；Take 只认未过期行）。
	// 独立索引：惰性清理与 Take 的过期判定都走它。
	ExpiresAt time.Time `gorm:"index"`
}

// TableName 物理表名（登记核对与 RLS 面不涉及本表：无 TeamID 维度）。
func (OidcFlow) TableName() string { return "bq_oidc_flow" }
