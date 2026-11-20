// 用户资产作用域（批次六百二十六）：按用户启停插件（包/专家/MCP/技能）的持久面。
package model

import "time"

// 用户资产作用域的层与资产种类词表（封闭枚举；写面校验 + 视图分组共用）。
const (
	// AssetLayerAdmin 管理员天花板（按用户黑名单；缺省全允许，管理员勾掉即禁）。
	AssetLayerAdmin = "admin"
	// AssetLayerSelf 用户自助收窄（只能在天花板剩余集内再关）。
	AssetLayerSelf = "self"

	AssetKindPack   = "pack"   // 领域包（派生到包内专家/技能/声明的 MCP）
	AssetKindExpert = "expert" // 专家 slug
	AssetKindMCP    = "mcp"    // MCP server 名
	AssetKindSkill  = "skill"  // 技能名
)

// AssetLayers 合法层（写面校验）。
func AssetLayers() []string { return []string{AssetLayerAdmin, AssetLayerSelf} }

// AssetKinds 合法资产种类（写面校验/视图分组顺序）。
func AssetKinds() []string {
	return []string{AssetKindPack, AssetKindExpert, AssetKindMCP, AssetKindSkill}
}

// UserAssetToggle 单条用户禁用（黑名单语义：存在且 Disabled=true = 该层禁用该资产）。
//
// 为什么只存禁用行：缺省全允许 ⇒ 空表 = 存量用户零迁移零配置；写面按"整层全量替换"
// （一个事务内 delete where username+layer + insert 新集），与 SetExpertSkills 同款幂等
// 语义。两层同表（layer 区分）——管理员层与本人层互不覆盖，有效可用 = 全局 ∧ 非 admin
// ∧ 非 self。
//
// ⚠️ Username 引用 bq_user.username（非外键：删用户的清理走管理面，与 TeamMember 同
// 口径）。AssetKey 是资产的稳定键：包名 / 专家 slug / MCP server 名 / 技能名——四类共用
// 一列（kind 区分），避免四张表四套读写面。表 bq_user_asset_toggle。
type UserAssetToggle struct {
	Username  string    `gorm:"primaryKey;size:64" json:"username"`
	Layer     string    `gorm:"primaryKey;size:8" json:"layer"`
	Kind      string    `gorm:"primaryKey;size:8" json:"kind"`
	AssetKey  string    `gorm:"primaryKey;size:128" json:"asset_key"`
	Disabled  bool      `json:"disabled"`
	UpdatedBy string    `gorm:"size:64" json:"updated_by,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (UserAssetToggle) TableName() string { return "bq_user_asset_toggle" }
