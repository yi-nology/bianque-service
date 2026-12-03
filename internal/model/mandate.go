// mandate.go — 授权快照（批次五百二十六，方案 §3.3）。
//
// 为什么需要它：本仓此前只记 policy_mode（「用什么档跑」），回答不了「凭什么被允许
// 跑」，更回答不了「规则改了以后，这个会话的授权今天还成立吗」。会话被人的消息唤醒
// 时**没有任何重校验点**——规则收紧之后，昨天按旧规则接下的活今天照样继续跑。
//
// 四条不可变纪律（由 repo 与用例共同钉住）：
//
//	一条 subject 只有一条快照（唯一索引）——扩大范围就新开会话/新开单，不原地改。
//	可变的只有 revoked_at / revoke_reason 两列（撤销是**事实变更**，不是重写历史）。
//	strength 存的是**判定原话**（admission.Disposition 的字面量 explicit/inferred/
//	ignore），不翻译成「有权/无权」——那是第二个判定。
//	facets 存的是**授权时点各面指纹**：重校验按面比，只吊销受影响的授权；
//	只存总版本号会退化成「改一个能力词就全量失效」，而那不是谨慎，是噪音。
package model

import "time"

// Mandate 授权快照。表 bq_mandate。
type Mandate struct {
	ID uint64 `gorm:"primaryKey"`
	// SubjectKind/SubjectID 授权对象（session / ticket）。
	SubjectKind string `gorm:"size:16;uniqueIndex:idx_bq_mandate_subject,priority:1"`
	SubjectID   string `gorm:"size:64;uniqueIndex:idx_bq_mandate_subject,priority:2"`

	// Strength 授权强度 = 判定原话（explicit|inferred|ignore）；Basis 依据（
	// addressed|followup|admission:<cell>|…），给人读，不参与判定。
	Strength string `gorm:"size:16"`
	Basis    string `gorm:"size:64"`
	// ScopeJSON 作用域快照（来源/群/项目/仓库）；自由形态，只作留证。
	ScopeJSON string `gorm:"type:text"`

	// PolicyVersion 授权时点的策略总版本；FacetsJSON 各授权面指纹
	// （{"roles":"…","admission":"…"}，缺面=该面不参与重校验）。
	PolicyVersion string `gorm:"size:32;index"`
	FacetsJSON    string `gorm:"type:text"`

	GrantedAt time.Time `gorm:"index"`
	// RevokedAt 非空 = 已吊销；RevokeReason 枚举（human|policy_changed|…）。
	RevokedAt    *time.Time `gorm:"index"`
	RevokeReason string     `gorm:"size:64"`
}

// TableName 表名单源。
func (Mandate) TableName() string { return "bq_mandate" }

// Mandate 吊销原因码（枚举而非文案：消费方按码分桶，本仓错误文本判定族的教训在
// 授权面同样成立）。
const (
	// MandateRevokeHuman 人主动撤销。
	MandateRevokeHuman = "human"
	// MandateRevokePolicyChanged 重校验失败（授权面变了且本授权依赖该面）。
	MandateRevokePolicyChanged = "policy_changed"
	// MandateRevokeCorrupt 快照不可解析（fail-closed，宁可拒唤醒也不猜）。
	MandateRevokeCorrupt = "corrupt_snapshot"
)

// IsRevoked 是否已吊销。
func (m *Mandate) IsRevoked() bool { return m != nil && m.RevokedAt != nil }
