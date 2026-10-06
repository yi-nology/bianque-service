// credential.thrift — 凭证平面域契约（spec 2026-09-11-credential-plane-design §10；与 web/src/types/api.ts 一一对应）
// （拆分自 bianque.thrift；包名=文件名，见 bianque.thrift 头注；系统级审计见 audit.thrift）。

struct FieldDefView {
    1: string name        (api.json="name")
    2: string title       (api.json="title")
    3: string kind        (api.json="kind")       // string|int|bool|enum|secret|secret_multiline|credential_ref
    4: bool required      (api.json="required")
    5: string default_val (api.json="default")     // thrift 保留字规避：wire 名仍为 default
    6: list<string> options (api.json="options")
    7: string placeholder (api.json="placeholder")
    8: string help        (api.json="help")
    9: string ref_type    (api.json="ref_type")    // kind=credential_ref 的目标类型
    10: string mask       (api.json="mask")        // hidden|fingerprint
}

struct CredentialTypeView {
    1: string name     (api.json="name")
    2: string title    (api.json="title")
    3: string maturity (api.json="maturity")
    4: list<FieldDefView> fields (api.json="fields")
    5: bool testable   (api.json="testable")
    6: string category (api.json="category") // 领域分组（配置中心）：hosts|kubernetes|observability|knowledge|collab|itsm|storage；空=未分组（控制台归「其他」）
}

struct CredentialView {
    1: string name          (api.json="name")
    2: string type          (api.json="type")
    3: bool enabled         (api.json="enabled")
    4: map<string,string> masked (api.json="masked")   // 掩码视图，永不回明文
    5: list<string> labels  (api.json="labels")
    6: string last_test_at  (api.json="last_test_at")
    7: bool last_test_ok    (api.json="last_test_ok")
    8: bool has_last_test   (api.json="has_last_test")
    9: string last_test_reason (api.json="last_test_reason")
    10: string created_at   (api.json="created_at")
    11: string updated_at   (api.json="updated_at")
    12: list<string> staged_servers (api.json="staged_servers") // 当前装载该凭证的运行中 server
    13: list<string> used_by_packs (api.json="used_by_packs")   // requires_credentials 引用该类型的领域包
    14: string scope   (api.json="scope")     // 作用域（批次九十四）：global|team|user
    15: string team_id (api.json="team_id")
    16: string creator (api.json="creator")
}

struct CredentialResyncView {
    1: string server          (api.json="server")
    2: list<string> refs      (api.json="refs")
    3: list<string> staged    (api.json="staged")
    4: list<string> skipped   (api.json="skipped")  // "name(reason)" 形态
}

struct CredentialResyncListView {
    1: list<CredentialResyncView> servers (api.json="servers")
}

struct ListCredentialTypesView {
    1: list<CredentialTypeView> types (api.json="types")
}

struct ListCredentialsView {
    1: list<CredentialView> credentials (api.json="credentials")
}

struct CreateCredentialReq {
    1: string name   (api.json="name")
    2: string type   (api.json="type")
    3: map<string,string> fields (api.json="fields")
    4: list<string> labels (api.json="labels")
    5: string scope  (api.json="scope")    // 作用域三档（批次九十四）：global|team|user；空=global
    6: string team_id (api.json="team_id") // scope=team 必填（团队 slug）
}

struct UpdateCredentialReq {
    1: string name   (api.json="name")
    2: map<string,string> fields (api.json="fields") // secret 留空=保持不变
    3: list<string> labels (api.json="labels")
    4: string scope  (api.json="scope")    // 作用域调整（批次九十四）；空=保持不变
    5: string team_id (api.json="team_id") // scope=team 必填
}

struct DeleteCredentialReq {
    1: string name (api.json="name")
}

struct CredentialDeleteView {
    1: string name (api.json="name")
    2: list<string> staged_servers (api.json="staged_servers")
}

struct SetCredentialEnabledReq {
    1: string name    (api.json="name")
    2: bool enabled   (api.json="enabled")
}

struct TestCredentialReq {
    1: string name (api.json="name")
}

struct CredentialTestView {
    1: bool supported (api.json="supported") // 类型未声明测试=false
    2: bool skipped   (api.json="skipped")   // 前置守卫不满足（如 mode=local）
    3: bool ok        (api.json="ok")
    4: string reason  (api.json="reason")
    5: i64 latency_ms (api.json="latency_ms")
}

// OAuth2 动态授权（批次一百九十七 R8）：authorize 由 admin 发起换跳转 URL；
// callback 为 IdP 302 落点（匿名+state 单次对账，handler 直写 HTML 不落信封——
// mcp/oauth/callback 同款语义）。token 恒 secret 字段密封，不进任何响应体。
struct CredOAuthAuthorizeReq {
    1: required string name (api.json="name")
}

struct CredOAuthAuthorizeView {
    1: string name     (api.json="name")
    2: string auth_url (api.json="auth_url")
}

struct CredOAuthCallbackReq {
    1: string code  (api.query="code")
    2: string state (api.query="state")
}

struct CredOAuthCallbackView {
    1: string instance (api.json="instance")
    2: string message  (api.json="message")
}

struct CredentialNlDraftReq {
    1: required string text (api.json="text") // 自然语言描述（≤1000 字；LLM 产草稿不落库；secret 类字段服务端强制剥离）
}

struct CredentialNlDraftView {
    1: bool ok     (api.json="ok")             // true=草稿已过服务端注册表校验（type/实例名/字段集）
    2: string type (api.json="type")           // 凭证类型名（名册内）
    3: string name (api.json="name")           // 实例名
    4: map<string,string> fields (api.json="fields") // 仅非敏感字段；secret 类在确认表单粘贴（不进对话/草稿）
    5: list<string> labels (api.json="labels")
    6: string scope (api.json="scope")         // global|team|user；缺省 global
    7: list<string> issues (api.json="issues") // ok=false：生成/校验问题清单
    8: string message (api.json="message")    // 附注话术（如 secret 已剥离提示/自修轮标注）
}
