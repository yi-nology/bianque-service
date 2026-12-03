// assetscope.thrift — 用户资产作用域契约（批次六百二十六）：
// 按用户启停插件（包/专家/MCP/技能）。两层治理：管理员天花板（黑名单）+ 本人收窄；
// 只做减法（有效 = 全局 ∧ 非管理员禁 ∧ 非本人禁）。拆分自 bianque.thrift；包名=文件名。

// AssetScopeItemView 单个资产的可用面视图项。
// 五个状态位各有消费面：global_enabled=全局启停；admin_denied=管理员天花板；
// self_disabled=本人开关；locked=基座锁定（不可开关）；effective_enabled=最终可用。
struct AssetScopeItemView {
    1: string kind             (api.json="kind")              // pack|expert|mcp|skill
    2: string key              (api.json="key")
    3: string label            (api.json="label")
    4: string pack             (api.json="pack")              // 归属包（空=平台级/conf 原生）
    5: bool global_enabled     (api.json="global_enabled")
    6: bool admin_denied       (api.json="admin_denied")
    7: bool self_disabled      (api.json="self_disabled")
    8: bool locked             (api.json="locked")
    9: bool effective_enabled  (api.json="effective_enabled")
}

// AssetSurfaceView 四类资产的作用域视图（固定分组顺序：包/专家/MCP/技能）。
struct AssetSurfaceView {
    1: string username                          (api.json="username")
    2: list<AssetScopeItemView> packs           (api.json="packs")
    3: list<AssetScopeItemView> experts         (api.json="experts")
    4: list<AssetScopeItemView> mcps            (api.json="mcps")
    5: list<AssetScopeItemView> skills          (api.json="skills")
}

// SetAssetScopeReq 本人开关写入（整层全量替换的**禁用集**；空集=该层全允许）。
struct SetAssetScopeReq {
    1: list<string> packs    (api.json="packs")
    2: list<string> experts  (api.json="experts")
    3: list<string> mcps     (api.json="mcps")
    4: list<string> skills   (api.json="skills")
}

// UserAssetScopeReq 指定用户读取（admin 天花板编辑器）。
struct UserAssetScopeReq {
    1: string username (api.path="username")
}

// SetUserAssetScopeReq 指定用户天花板写入（admin；整层全量替换的禁用集）。
struct SetUserAssetScopeReq {
    1: string username (api.path="username")
    2: list<string> packs    (api.json="packs")
    3: list<string> experts  (api.json="experts")
    4: list<string> mcps     (api.json="mcps")
    5: list<string> skills   (api.json="skills")
}