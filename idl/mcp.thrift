// mcp.thrift — MCP 工具底座契约：server 清单/运行时启停
// （拆分自 bianque.thrift；包名=文件名，见 bianque.thrift 头注）。

struct McpServerView {
    1: string name        (api.json="name")
    2: string command     (api.json="command")
    3: bool enabled       (api.json="enabled")     // 有效状态 = 配置启用 ∧ 运行时未禁用
    4: list<string> tools (api.json="tools")       // 授予关系推导（allow 空=全部工具）
    5: list<string> granted_by (api.json="granted_by")
    6: bool overridden    (api.json="overridden")  // 配置启用但被运行时禁用
    7: list<string> used_by_skills (api.json="used_by_skills") // requires_mcp 反查
    8: string manifest_version (api.json="manifest_version") // tool_manifest 契约版本（无清单为空）
    9: list<string> declared_tools (api.json="declared_tools")     // 清单声明面
    10: list<string> undeclared_tools (api.json="undeclared_tools") // 显式授予但清单未声明（灰色 Tag）
    11: bool conf_enabled    (api.json="conf_enabled")    // 配置层启用（批次五十六 B 两态外显：conf ∧ runtime 才有效）
    12: bool runtime_enabled (api.json="runtime_enabled") // 运行时启停（bq_mcp_toggle）
    13: string status        (api.json="status")          // 连接态 connected|failed|disabled|off|unknown（unknown=懒建连未首次使用）
    14: string transport     (api.json="transport")       // stdio|http（并发档/探活方式随传输而异）
    15: i64 tool_count       (api.json="tool_count")      // 目录实列工具数（未建连=0）
    16: string last_error    (api.json="last_error")      // 最近探活错误内联（排障免登机）
    17: string failure_kind  (api.json="failure_kind")    // failed 归类 timeout|connection|protocol|unknown
    18: list<ToolRisk> tool_risks (api.json="tool_risks")  // 工具风险级（注解推导；批次五十六 A 注解消费）
    19: string auth_url      (api.json="auth_url")         // authorization_required 时的在途授权 URL（控制台按钮跳转）
    20: bool has_auth        (api.json="has_auth")         // conf 配置了 OAuth2 授权
    // 治理面（批次一百八十七）：包声明溯源+激活位+凭证绑定（生效视图=定义或 DB 覆盖后）。
    21: string from_pack        (api.json="from_pack")        // 声明来源包（空=conf 原生条目，激活归 conf）
    22: bool pack_activated     (api.json="pack_activated")   // 包声明 server 激活位（DB 覆盖层）
    23: list<string> credentials (api.json="credentials")    // 生效凭证绑定（定义内引用或 DB 覆盖后）
    24: bool creds_overridden   (api.json="creds_overridden") // 绑定被 DB 覆盖中
}

struct ToolRisk {
    1: string name  (api.json="name")
    2: string level (api.json="level") // low|medium|high（readOnly→low/destructive→high/其余 medium，对标 ZCode）
}

// OAuth 授权回调（批次五十六 C）：IdP 重定向落点。设计修正——端点匿名不挂
// requireAdmin（IdP 302 回来是裸 GET，浏览器不带 Bearer）；CSRF 防护由 state
// 对账承担（单次、5min TTL、服务端持有 verifier），code 一次性且交换需服务端
// 密钥，匿名可见不构成风险。
struct OAuthCallbackReq {
    1: string code  (api.query="code")
    2: string state (api.query="state")
}

struct OAuthCallbackView {
    1: string server  (api.json="server")
    2: string message (api.json="message")
}

struct SetMcpEnabledReq {
    1: string name    (api.json="name")
    2: bool enabled   (api.json="enabled")
}

struct McpToggleView {
    1: string name    (api.json="name")
    2: bool enabled   (api.json="enabled")
}

// MCP 治理变更（批次一百八十七）：激活位/凭证绑定 DB 覆盖。三轴可选——optional 字段
// 缺省=不改动该轴；activated 仅对包声明条目可改（conf 原生条目激活归 conf，服务端拒）。
struct SetMcpGovernanceReq {
    1: string server                      (api.json="server")
    2: optional bool activated            (api.json="activated")
    3: optional list<string> credentials  (api.json="credentials")      // 绑定覆盖（整体替换）
    4: optional bool clear_credentials    (api.json="clear_credentials") // 撤覆盖跟随定义
}

struct McpGovernanceView {
    1: string server    (api.json="server")
    2: bool activated   (api.json="activated")
}

// MCP 主动探测（批次三百二十四，对标 octop probe 调试闭环）：真实建连 + tools/list，
// 返回连接态与工具明细。此前清单页连接态=list 惰性探针被动推导（无主动探活钮）、
// 工具只有名字+风险色（无描述无 schema）——后端原语 ProbeServerStatusDial 与 eino
// Info 全在，只差透出。目录有缓存（agentkit 每连接仅首次线上 ListTools），重复探测廉价。
struct McpProbeReq {
    1: string name (api.json="name")
}

struct McpToolDetailView {
    1: string name         (api.json="name")
    2: string description  (api.json="description")
    3: string risk         (api.json="risk")          // low|medium|high（注解推导；空=未注解）
    4: string input_schema (api.json="input_schema")  // JSON Schema 原文（eino 类型化通道；空=取不到）
}

struct McpProbeView {
    1: string name         (api.json="name")
    2: string status       (api.json="status")       // connected|failed|unknown|authorization_required
    3: string last_error   (api.json="last_error")
    4: string failure_kind (api.json="failure_kind") // timeout|connection|protocol|unknown
    5: i64 tool_count      (api.json="tool_count")
    6: string auth_url     (api.json="auth_url")     // authorization_required 时的在途授权 URL
    7: i64 elapsed_ms      (api.json="elapsed_ms")   // 探测耗时（建连+列举）
    8: list<McpToolDetailView> tools (api.json="tools")
}

struct ListMcpView {
    1: list<McpServerView> servers (api.json="servers")
}
