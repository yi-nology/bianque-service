// webhook.thrift — 通用 webhook 事件源（批次八十四，spec docs/COMPETENCE_UPLIFT_SPEC §3）：
// 外部事件按源接入 /api/v1/hooks/:source（鉴权 Bearer token 或 HMAC 签名），过滤/模板
// 渲染后建会话（机器身份 creator=webhook:<name>）。管理面 CRUD 仅 admin；
// secret 仅创建/重置响应返回一次，列表/详情不外露。filters 为 JSON 数组字符串
//（[{path,op,value}]，op ∈ eq|ne|contains|exists|regex），服务端解析校验。

struct WebhookSourceView {
    1: string name                (api.json="name")
    2: string entry               (api.json="entry")
    3: string expert_slug         (api.json="expert_slug")
    4: string host                (api.json="host")
    5: string cluster             (api.json="cluster")
    6: string filters             (api.json="filters")
    7: string template            (api.json="template")
    8: bool signature_required    (api.json="signature_required")
    9: i32 rate_per_min           (api.json="rate_per_min")
    10: bool enabled              (api.json="enabled")
    11: string secret             (api.json="secret")       // 仅创建/重置响应非空
    12: string created_at         (api.json="created_at")
    13: string updated_at         (api.json="updated_at")
    14: string sink               (api.json="sink")         // 空=建会话(现状)|memory=事件→事实卡候选(批次九十一)
    15: string team_id            (api.json="team_id")      // 团队作用域（批次一百一十二；空=全局）
}

// WebhookFilter 过滤器行（WebhookSourceView.filters JSON 数串的内层 schema，
// 前端 JSON.parse 用——非独立 wire 字段，与 session.PendingTargetOption 同例）。
struct WebhookFilter {
    1: string path           (api.json="path")                    // 事件体字段路径
    2: string op             (api.json="op")                      // eq|ne|contains|exists|regex
    3: optional string value (api.json="value")                   // exists 可缺省
}

struct WebhookSourceList {
    1: list<WebhookSourceView> items (api.json="items")
}

struct CreateWebhookSourceReq {
    1: required string name           (api.json="name")
    2: required string entry          (api.json="entry")            // incident|patrol|query|chain
    3: string expert_slug             (api.json="expert_slug")      // 专家/链 slug（链视图成员；空=自动路由）
    4: string host                    (api.json="host")
    5: string cluster                 (api.json="cluster")
    6: string filters                 (api.json="filters")          // JSON 数组字符串（可空）
    7: string template                (api.json="template")         // {{path}} 占位（可空=载荷原文）
    8: optional bool signature_required (api.json="signature_required")
    9: i32 rate_per_min               (api.json="rate_per_min")     // 0=不限
    10: optional bool enabled         (api.json="enabled")
    11: string sink                   (api.json="sink")             // 空=建会话|memory=事件→事实卡候选（锚点 host/cluster 必配一）
    12: string team_id                (api.json="team_id")          // 团队作用域（批次一百一十二；空=全局，仅 admin）
}

struct UpdateWebhookSourceReq {
    1: required string name           (api.path="name")
    2: required string entry          (api.json="entry")
    3: string expert_slug             (api.json="expert_slug")
    4: string host                    (api.json="host")
    5: string cluster                 (api.json="cluster")
    6: string filters                 (api.json="filters")
    7: string template                (api.json="template")
    8: optional bool signature_required (api.json="signature_required")
    9: i32 rate_per_min               (api.json="rate_per_min")
    10: optional bool enabled         (api.json="enabled")
    11: string sink                   (api.json="sink")             // 空=建会话|memory=事件→事实卡候选
    12: string team_id                (api.json="team_id")          // 团队作用域（批次一百一十二；空=改回全局仅 admin 可为）
}

struct SourceNameReq {
    1: required string name           (api.path="name")
}

struct ResetSecretView {
    1: string name                    (api.json="name")
    2: string secret                  (api.json="secret")
}

struct ListWebhookEventsReq {
    1: required string name           (api.path="name")
    2: optional i32 limit             (api.query="limit")
}

struct WebhookEventView {
    1: i64 id                         (api.json="id")
    2: string source                  (api.json="source")
    3: string status                  (api.json="status")      // accepted|rejected
    4: string reason                  (api.json="reason")
    5: string session_id              (api.json="session_id")
    6: string payload                 (api.json="payload")
    7: string created_at              (api.json="created_at")
}

struct WebhookEventList {
    1: list<WebhookEventView> items   (api.json="items")
}

struct IngestWebhookReq {
    1: required string source         (api.path="source")   // 载荷为原始 JSON 体（handler 体直解析）
}

struct IngestWebhookView {
    1: bool accepted                  (api.json="accepted")
    2: string reason                  (api.json="reason")      // filtered 等非动作原因
    3: string session_id              (api.json="session_id")
}
