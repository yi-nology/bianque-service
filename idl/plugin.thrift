// plugin.thrift — 插件域契约（批次五十三市场运行时）：
// 只读总览（领域包=插件：组成聚合 + 环境前提满足态）+ 管理/市场面（安装/升级/卸载/
// 包级启停 + mirror 浏览）。拆分自 bianque.thrift；包名=文件名。

struct CredentialRequirementView {
    1: string type     (api.json="type")
    2: bool satisfied  (api.json="satisfied")
}

struct McpDepView {
    1: string name        (api.json="name")
    2: string min_version (api.json="min_version")
}

struct PluginView {
    1: string name       (api.json="name")
    2: string dir        (api.json="dir")
    3: string version    (api.json="version")
    4: string description (api.json="description")
    5: i32 api_version   (api.json="api_version")
    6: list<string> experts (api.json="experts")
    7: list<string> skills  (api.json="skills")
    8: list<string> mcp_manifests (api.json="mcp_manifests")
    9: list<string> credential_types (api.json="credential_types")
    10: list<CredentialRequirementView> requires_credentials (api.json="requires_credentials")
    11: list<string> depends_skills (api.json="depends_skills")
    12: list<McpDepView> depends_mcp (api.json="depends_mcp")
    13: list<string> provides_skills (api.json="provides_skills")
    14: list<string> provides_experts (api.json="provides_experts")
    15: string changelog (api.json="changelog")
    16: list<string> chains (api.json="chains") // 包声明链 slug（门面第四资产）
}

struct ListPluginsView {
    1: list<PluginView> plugins (api.json="plugins")
}

// ── 管理面（批次五十三市场运行时）──

// PluginToolSurfaceView 包级工具授权面（批次四百四十三，供应链透明面）。
// 「装这个包 = 放开了这些工具」的如实呈现（per-expert 的最小权限 lint 看单个专家，
// 包级聚合面此前没有）。
struct PluginToolSurfaceView {
    1: list<string> servers (api.json="servers")     // 涉及的 MCP server
    2: i32 grants (api.json="grants")                 // 授权条目数（专家 × server）
    3: list<string> tools (api.json="tools")           // 具体授权（server/tool；server/* = 全量授予）
    4: list<string> destructive (api.json="destructive") // 变更面（破坏性）工具
}

// PluginDiagnosticView 插件登记 × experts/ 实盘对账诊断（批597，对标 ZCode
// PluginDiagnosticCode）。codes 封闭词表与 internal/service/plugin/reconcile.go 的
// DiagCodes 逐字互指（词表锁测试 reconcile_test.go TestDiagCodesLockedVocabulary 钉住）：
//   register_missing / fingerprint_drift / source_mismatch / dir_missing / pack_manifest_missing
// severity: informational=观测+已自愈；warning=观测+需人工。
struct PluginDiagnosticView {
    1: string code     (api.json="code")
    2: string severity (api.json="severity")
    3: string detail   (api.json="detail")
}

struct PluginAdminView {
    1: string name        (api.json="name")
    2: string source      (api.json="source")      // core|market
    3: string origin      (api.json="origin")      // 市场来源域名
    4: string version     (api.json="version")
    5: string description (api.json="description")
    6: bool disabled      (api.json="disabled")    // 包级禁用（加载期整包跳过）
    7: list<string> experts (api.json="experts")
    8: string fingerprint (api.json="fingerprint") // pack.yaml sha256
    9: string installed_at (api.json="installed_at")
    10: bool dir_present  (api.json="dir_present") // experts/ 目录在位（漂移可见）
    11: optional PluginDerivedFrom derived_from (api.json="derived_from") // 专家级迷你包血缘（子集安装产物，2026-10-05 批）
    12: optional bool derived_stale (api.json="derived_stale") // 源包在位版本 ≠ 派生时版本（源包升级后未重派生）
    13: optional PluginToolSurfaceView tool_surface (api.json="tool_surface") // 批次四百四十三：包级工具授权面（供应链透明）
    14: list<PluginDiagnosticView> diagnostics (api.json="diagnostics") // 批597：对账诊断（informational=已自愈观测；warning=需人工）
}

// 专家级迷你包派生血缘（bq-markettool install --expert 写入 provenance.json；
// spec 2026-10-05-per-expert-install §3）。
struct PluginDerivedFrom {
    1: string pack (api.json="pack")
    2: string version (api.json="version")
    3: string expert (api.json="expert")
}

struct ListPluginAdminView {
    1: list<PluginAdminView> plugins (api.json="plugins")
}

struct InstallPluginReq {
    1: string path     (api.json="path")     // bundle（目录或 zip；zip 顶层为包内容或单层包目录）
    2: optional string expected_fingerprint (api.json="expected_fingerprint") // 批次四百三十八：供应链完整性期望值（pack.yaml sha256；非空即校验，不符即拒；空=TOFU 语义不变）
    3: optional bool allow_missing_deps (api.json="allow_missing_deps")       // 批次四百四十二：强制安装（跳过未满足的环境前提 depends_on；默认=缺前提即拒）
    4: optional bool allow_destructive_tools (api.json="allow_destructive_tools") // 批次四百四十三：知情同意（包带入变更面/破坏性工具授权时须显式确认；默认=即拒）
}

struct PluginOpView {
    1: bool ok                  (api.json="ok")
    2: string name              (api.json="name")
    3: PluginAdminView plugin   (api.json="plugin") // 卸载成功时为空对象
}

struct UpgradePluginReq {
    1: string name     (api.path="name")
    2: string path     (api.json="path")   // 新版 bundle
    3: optional string expected_fingerprint (api.json="expected_fingerprint") // 批次四百三十八：供应链完整性期望值（pack.yaml sha256）
    4: optional bool allow_missing_deps (api.json="allow_missing_deps")       // 批次四百四十二：强制升级（跳过未满足的环境前提 depends_on）
    5: optional bool allow_destructive_tools (api.json="allow_destructive_tools") // 批次四百四十三：知情同意（升级带入变更面/破坏性工具授权时须显式确认）
}

struct PluginNameReq {
    1: string name     (api.path="name")
}

struct SetPluginEnabledReq {
    1: string name     (api.path="name")
    2: bool enabled    (api.json="enabled")
}

// MarketEntryView 市场目录行（批598 A 段：hub 索引 × 本机登记态合并视图）。
// 1-4 为历史残留字段（本市场此前无真实数据源，恒空/恒缺省）：
//   id=包名（与 name 同值，前端旧渲染面兼容）；category 恒空（index.json 无
//   分类面，商店卡只做搜索+徽标，YAGNI）；installable=可装（未装=可装；已装
//   再点安装会被「已存在」拒绝，升级走既有 upgrade 端点）。
// 5-14 为批598 实数据面（index.json 事实源 + bq_plugin 登记态徽标）。
struct MarketEntryView {
    1: string id          (api.json="id")
    2: string name        (api.json="name")
    3: string category    (api.json="category")
    4: bool installable   (api.json="installable")
    5: string version     (api.json="version")
    6: i32 api_version    (api.json="api_version")
    7: string description (api.json="description")
    8: list<string> experts (api.json="experts")
    9: i32 skills         (api.json="skills")
    10: i32 changes       (api.json="changes")
    11: bool chain        (api.json="chain")   // 自带诊断链（chain.yaml）
    12: bool installed    (api.json="installed")
    13: string installed_version (api.json="installed_version")
    14: optional bool version_stale (api.json="version_stale") // 已装且与 hub 版本不同（可升级徽标）
}

struct ListMarketView {
    1: list<MarketEntryView> entries (api.json="entries")
    2: string hub_url      (api.json="hub_url")       // 本次目录实际来源（conf market.hub_url 或缺省官方 hub）
    3: string generated_at (api.json="generated_at")  // index.json 生成时间（读不到=空）
}

struct MarketInstallReq {
    1: string name (api.path="name") // hub 索引中的包名
    2: optional bool allow_destructive_tools (api.json="allow_destructive_tools") // 批598：知情同意（包带入变更面/破坏性工具授权时须显式确认；缺省=即拒）——市场路径与手工 bundle 安装同一披露闭环
}
