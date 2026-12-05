// 诊断链域：链模板与断点续跑状态。
package model

import (
	"time"
)

type ChainTemplate struct {
	ID          string `gorm:"size:32;primaryKey" json:"id"`
	Slug        string `gorm:"size:128;uniqueIndex" json:"slug"` // ^workflow/custom/[a-z0-9-]+$
	Name        string `gorm:"size:128" json:"name"`
	Description string `gorm:"size:512" json:"description"`
	Spec        []byte `gorm:"type:text" json:"spec"` // agents.ChainDef JSON
	// ── M4-A 版本指针（bq_chain_revision 为历史面；Spec 仍是运行时唯一读取面）──
	// PublishedRev 当前发布修订号（0=从未发布/legacy 直存）。
	PublishedRev int `gorm:"not null;default:0" json:"published_rev"`
	// LiveHash 发布时刻 spec 哈希（与当前 Spec 哈希不等 ⇒ drifted，见 chain_version.go）。
	LiveHash string `gorm:"size:64" json:"live_hash,omitempty"`
	Enabled  bool   `json:"enabled"`
	// TeamID 团队作用域（批次一百一十六，拍板点落定「按资产」）：空=全局（admin 建，
	// 全员可用）；非空=团队自有链（建团者/owner/成员建，异队不可见不可用）。包声明链
	// （packChains）不落本表不受影响——团队化只覆盖用户创建的自定义链。
	TeamID    string    `gorm:"size:32;index" json:"team_id,omitempty"`
	CreatedBy string    `gorm:"size:64" json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (ChainTemplate) TableName() string { return "bq_chain_template" }

// Setting 运行时可变配置 KV（settings 页，spec 2026-09-20-console-settings-page）：
// value 按键自解释——`llm.overrides` 存 LLM 文件配置的覆盖 JSON；`llm.api_key` 存
// 主密钥密封后的 API Key（credentials.MasterKey.Seal 密文，不落明文）。

type ChainResume struct {
	SessionID string `gorm:"primaryKey;size:64" json:"session_id"`
	ChainSlug string `gorm:"size:128" json:"chain_slug"`
	InputSHA  string `gorm:"size:64" json:"input_sha"` // 原始用户输入 sha256（flowInput 含历史会漂移，不可用）
	// Nodes 已完成只读节点进度（JSON 数组：path/ref/report 三字段，ref=专家 slug 或工具引用；
	// 复用时 path+ref 双重比对，链定义被编辑导致身份不符的节点不复用）。
	Nodes string `gorm:"type:text" json:"nodes"`
	// Pinned 人工退回重跑锚点保护（#26）：旧轮收尾的 clearChainResume 会把「已跑完」
	// 锚点删掉——而退回重跑在旧轮仍在飞时就要先种锚点。Pinned=true 时收尾不删，
	// loadChainResume 命中并消费后自动解除，恢复正常「跑完即删」语义。
	Pinned    bool      `gorm:"index" json:"pinned"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (ChainResume) TableName() string { return "bq_chain_resume" }

// InstanceHeartbeat 实例心跳租约（批次一百三十三）：每副本后台周期 upsert 存活标记。
// RecoverInterrupted 借此判定他副本存活——心跳新鲜的副本名下 running 会话免检（长步骤
// 事件静默期不再被他副本按死主静默阈值误收）；租约过期的副本名下会话不等静默阈值
// 快速回收。行数=副本数，量级极小。表 bq_instance_heartbeat。
