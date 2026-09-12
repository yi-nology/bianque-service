// plugin.thrift — 插件总览域契约（领域包=插件：组成聚合 + 环境前提满足态，只读）
// （拆分自 bianque.thrift；包名=文件名，见 bianque.thrift 头注）。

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
}

struct ListPluginsView {
    1: list<PluginView> plugins (api.json="plugins")
}
