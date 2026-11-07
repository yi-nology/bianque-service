// 可插拔平面：专家 / MCP server / 插件的 DB 状态
// （文件管定义、DB 管状态）。
package model

import (
	"encoding/json"
	"time"
)

type ExpertToggle struct {
	Slug      string    `gorm:"primaryKey;size:128" json:"slug"`
	Disabled  bool      `json:"disabled"`
	UpdatedBy string    `gorm:"size:64" json:"updated_by,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
	// SkillsOverride 技能挂摘覆盖（页面运行时组合；spec 技能解耦）：nil=未覆盖（用文件基座）；
	// JSON 字符串数组=覆盖集（空数组=显式清空该专家技能）。约定：JSON 列 serializer:json + type:text。
	SkillsOverride json.RawMessage `gorm:"serializer:json;type:text" json:"skills_override,omitempty"`
}

func (ExpertToggle) TableName() string { return "bq_expert_toggle" }

// McpToggle MCP server 运行时治理覆盖（页面管理；批次一百八十七起承载三轴：
// 运行时禁用（与配置层 enabled 两态取与，语义不变）/ 包声明 server 激活位（仅
// FromPack 条目有意义——conf 原生条目激活仍归 conf）/ 凭证绑定覆盖（JSON []string
// 引用面，空=跟随定义））。表 bq_mcp_toggle。运行时禁用=派发时工具不可见（agent
// 会话内如实降级告知），Pool 进程不杀（零流量闲置，等闲置回收；mcpkit v0.12.0 起
// 才有确定性断连 API，但此处是「禁用」不是「重装配」——重新启用时复用既有连接更省
// 一次拨号）。池热换面另行处理（run.go govApply：旧池退役收口，宽限期后 Drain）。

type McpToggle struct {
	Server        string    `gorm:"primaryKey;size:128" json:"server"`
	Disabled      bool      `json:"disabled"`
	PackActivated bool      `json:"pack_activated"`                           // 包声明 server 激活位（conf 原生条目忽略）
	CredsOverride string    `gorm:"size:512" json:"creds_override,omitempty"` // JSON []string；空=跟随定义
	UpdatedBy     string    `gorm:"size:64" json:"updated_by,omitempty"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func (McpToggle) TableName() string { return "bq_mcp_toggle" }

// Plugin 插件（领域包）运行时登记（批次五十三市场运行时，docs/PLUGIN_CONTAINER_SPEC.md
// §2.4）。表 bq_plugin。「文件管定义、DB 管状态」的包级延伸：目录在 experts/ 是定义，
// 这张表是包的运行时身份（来源/版本/指纹/包级启停）。core 包 boot 播种（幂等）；
// market 包由安装流登记。包级禁用 = 加载期跳过整包（专家/技能/链/声明 server 一并消失）。

type Plugin struct {
	Name        string    `gorm:"primaryKey;size:128" json:"name"`  // 包名（pack.yaml name）
	Source      string    `gorm:"size:16" json:"source"`            // core|market（agents.PackSource*）
	Origin      string    `gorm:"size:128" json:"origin,omitempty"` // 市场来源（provenance base_url 域名）
	Version     string    `gorm:"size:64" json:"version,omitempty"` // pack.yaml version
	APIVersion  int       `json:"api_version"`
	Fingerprint string    `gorm:"size:64" json:"fingerprint,omitempty"` // pack.yaml sha256 hex
	Disabled    bool      `json:"disabled"`                             // 包级禁用（core 恒 false，写路径拒绝）
	UpdatedBy   string    `gorm:"size:64" json:"updated_by,omitempty"`
	InstalledAt time.Time `json:"installed_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (Plugin) TableName() string { return "bq_plugin" }

// Credential 凭证实例（凭证平面）：payload AES-256-GCM 加密落库，Masked 为掩码视图 JSON，
// API 永不回传明文（spec 2026-09-11-credential-plane-design §6）。
