// audit.thrift — 系统级审计域契约：分页查询（type 前缀过滤；信封内已脱敏）
// （拆分自 bianque.thrift；包名=文件名，见 bianque.thrift 头注；overview 域跨引本文件）。

struct ListAuditReq {
    1: string type_prefix (api.query="type_prefix")
    2: i32 limit          (api.query="limit")
    3: i32 offset         (api.query="offset")
}

struct AuditItemView {
    1: i64 id          (api.json="id")
    2: string type     (api.json="type")
    3: string level    (api.json="level")
    4: string payload  (api.json="payload")   // JSON 字符串直传（信封内已脱敏）
    5: string created_at (api.json="created_at")
}

struct AuditListView {
    1: list<AuditItemView> items (api.json="items")
}

// ── 管理操作审计面（批次二百六十六，企业级 P0）：bq_audit_log 防篡改哈希链，
// 与上方 ListAudit（bq_event 运行过程面）互补——本面收管理动作、缺省永保留。

struct ListAuditLogReq {
    1: string actor         (api.query="actor")
    2: string action_prefix (api.query="action_prefix")
    3: string from          (api.query="from")   // RFC3339；空=不限
    4: string to            (api.query="to")
    5: i32 limit            (api.query="limit")
    6: i32 offset           (api.query="offset")
}

struct AuditLogItemView {
    1: i64 id             (api.json="id")
    2: string ts          (api.json="ts")
    3: string actor       (api.json="actor")
    4: string role        (api.json="role")
    5: string action      (api.json="action")
    6: string resource_type (api.json="resource_type")
    7: string resource_id (api.json="resource_id")
    8: string ip          (api.json="ip")
    9: string detail      (api.json="detail")     // JSON 字符串直传（信封内已脱敏）
    10: string prev_hash  (api.json="prev_hash")
    11: string hash       (api.json="hash")
}

struct AuditLogListView {
    1: list<AuditLogItemView> items (api.json="items")
}

struct VerifyAuditLogReq {
    1: i64 from_id (api.query="from_id")  // 0=从链头
}

struct VerifyAuditLogView {
    1: bool ok               (api.json="ok")
    2: i64 checked           (api.json="checked")
    3: i64 first_broken_id   (api.json="first_broken_id")
    4: string reason         (api.json="reason")
    5: bool genesis_anchored (api.json="genesis_anchored") // 本次校验含创世锚（未开保留清扫）
}
