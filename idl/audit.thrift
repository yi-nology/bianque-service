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
