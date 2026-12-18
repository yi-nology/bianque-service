// requirement.thrift -- requirement domain wire contract (M1b, spec
// 2026-12-02-loopforge-full-lifecycle section 4.1). State machine:
// status = workflow states (open/in_progress/done/cancelled/failed),
// delivery_state independent (''/delivered/reopened); run states derived
// from linked sessions (see RequirementView.run_state). Manual channel:
// POST /requirements (login required); auto channels (webhook/ticket/im)
// are server-side ingestion hooks, no wire contract.
//
// Keyset pagination mirrors batch B1: ?cursor=&limit= (cursor =
// base64url(rfc3339nano|id); limit default 50, clamp 1..200; malformed
// cursor -> 400 REQ_INVALID; next_cursor empty = exhausted).

struct RequirementView {
    1: string title            (api.json="title")
    2: string status           (api.json="status")             // open|in_progress|done|cancelled|failed
    3: string priority         (api.json="priority")           // low|medium|high|urgent
    4: optional string owner   (api.json="owner")              // assignee (empty = unassigned)
    5: optional string delivery_state (api.json="delivery_state") // ''|delivered|reopened
    6: string source_type      (api.json="source_type")        // webhook|ticket|im|manual
    7: optional string team_slug (api.json="team_slug")
    8: optional string run_state (api.json="run_state")        // derived: running|awaiting_approval|pending_clarify (''=idle)
    9: i64 requirement_id      (api.json="requirement_id")     // numeric PK
    10: string created_at      (api.json="created_at")         // RFC3339
    11: string updated_at      (api.json="updated_at")         // RFC3339
    12: optional string source_ref (api.json="source_ref")     // manual rows never expose source_ref
    13: list<string> session_ids (api.json="session_ids")      // detail-only: linked sessions
    14: optional string chain_slug (api.json="chain_slug")     // bound workflow template (M4 market/LOOP dispatch)
}

struct CreateRequirementReq {
    1: string title            (api.json="title")
    2: string priority         (api.json="priority")           // empty = medium
    3: optional string owner   (api.json="owner")
    4: string team_slug        (api.json="team_slug")          // must be a team of the caller
    5: optional string chain_slug (api.json="chain_slug")      // bind workflow template => auto-dispatch on create
}

struct UpdateRequirementReq {
    1: i64 requirement_id      (api.path="requirement_id")
    2: optional string title   (api.json="title")
    3: optional string priority (api.json="priority")
    4: optional string owner   (api.json="owner")              // empty string = unassign
    5: optional string status  (api.json="status")             // legal transitions enforced; 409 on illegal
}

struct RequirementList {
    1: list<RequirementView> items (api.json="items")
    2: string next_cursor      (api.json="next_cursor")        // empty = exhausted
}

struct RequirementBoard {
    1: map<string,i64> counts  (api.json="counts")             // status -> count
    2: map<string,string> run_states (api.json="run_states")   // requirement_id -> derived run state (board items only)
}

// GetRequirementReq path-param request shared by get/deliver endpoints.
struct GetRequirementReq {
    1: i64 requirement_id      (api.path="requirement_id")
    2: optional bool force     (api.query="force")
}

struct LinkRequirementReq {
    1: i64 requirement_id      (api.path="requirement_id")
    2: required string session_id (api.json="session_id")
}

struct UnlinkRequirementReq {
    1: i64 requirement_id      (api.path="requirement_id")
    2: required string session_id (api.json="session_id")
}

struct DeleteRequirementReq {
    1: i64 requirement_id      (api.path="requirement_id")
    2: optional bool force     (api.query="force")             // required when sessions still linked (409 otherwise)
}

struct RequirementActionView {
    1: RequirementView requirement (api.json="requirement")
    // create 时自动派发失败原因（空=成功或未绑定模板）——需求已建，界面可据此重试派发。
    2: optional string dispatch_error (api.json="dispatch_error")
}

// DispatchRequirementReq manual (re)dispatch of the bound workflow template
// (M4 market / new-requirement LOOP, spec §6.3). Empty chain_slug = use the
// bound one; non-empty rebinds. Empty input = requirement title; empty host =
// localhost (same as chain Run defaults).
struct DispatchRequirementReq {
    1: i64 requirement_id      (api.path="requirement_id")
    2: optional string chain_slug (api.json="chain_slug")
    3: optional string input      (api.json="input")
    4: optional string host       (api.json="host")
}

struct DispatchRequirementView {
    1: string session_id       (api.json="session_id")
    2: string chain_slug       (api.json="chain_slug")          // effective template slug
    3: RequirementView requirement (api.json="requirement")
}

// 交付分析（LoopForge Observability 交付 Tab 对齐）：四段漏斗 + 下钻 + 明细。
struct DeliveryFunnelView {
    1: i32 total      (api.json="total")
    2: i32 dispatched (api.json="dispatched")
    3: i32 succeeded  (api.json="succeeded")
    4: i32 delivered  (api.json="delivered")
    5: i32 reopened   (api.json="reopened")
}

struct DeliveryOwnerRowView {
    1: string owner       (api.json="owner")
    2: i32 total          (api.json="total")
    3: i32 in_progress    (api.json="in_progress")
    4: i32 delivered      (api.json="delivered")
    5: double delivery_pct (api.json="delivery_pct")
}

struct DeliverySourceRowView {
    1: string source      (api.json="source")
    2: i32 total          (api.json="total")
    3: i32 dispatched     (api.json="dispatched")
    4: i32 delivered      (api.json="delivered")
}

struct DeliveryChainRowView {
    1: string chain_slug  (api.json="chain_slug")
    2: i32 total          (api.json="total")
    3: i32 dispatched     (api.json="dispatched")
    4: i32 succeeded      (api.json="succeeded")
    5: i32 delivered      (api.json="delivered")
    6: double delivery_pct (api.json="delivery_pct")
}

struct DeliveryDetailRowView {
    1: i64 id                        (api.json="id")
    2: string title                  (api.json="title")
    3: string owner                  (api.json="owner")
    4: string status                 (api.json="status")
    5: string delivery_state         (api.json="delivery_state")
    6: string source_type            (api.json="source_type")
    7: string chain_slug             (api.json="chain_slug")
    8: string latest_session_state   (api.json="latest_session_state")
    9: i32 session_count             (api.json="session_count")
    10: string updated_at            (api.json="updated_at")
}

struct DeliveryAnalyticsReq {
    1: optional i32 days (api.query="days") // 1–365，缺省 30
}

struct DeliveryAnalyticsView {
    1: i32 days                        (api.json="days")
    2: string generated_at             (api.json="generated_at")
    3: DeliveryFunnelView funnel       (api.json="funnel")
    4: list<DeliveryOwnerRowView> by_owner   (api.json="by_owner")
    5: list<DeliverySourceRowView> by_source (api.json="by_source")
    6: list<DeliveryChainRowView> by_chain   (api.json="by_chain")
    7: list<DeliveryDetailRowView> details   (api.json="details")
}

// ── 需求自动派发触发（LoopForge 定时任务「LOOP 触发」对齐，spec §6.3）──
// 按 cron 扫描选定状态、尚无关联会话（未跑过 LOOP）的需求，优先用需求绑定模板、
// 兜底用配置默认模板派发一次 chain 运行；每作用域（全局/团队）一份配置。

struct RequirementTriggerView {
    1: i64 id                       (api.json="id")
    2: string team_id               (api.json="team_id")            // ''=全局（admin 管理）；非空=团队
    3: bool enabled                 (api.json="enabled")
    4: string cron_expr             (api.json="cron_expr")
    5: list<string> statuses        (api.json="statuses")           // open|in_progress
    6: string chain_slug            (api.json="chain_slug")         // 默认模板（需求绑定优先）
    7: i32 max_dispatch             (api.json="max_dispatch")       // 单次最多派发 1..10
    8: string next_run_at           (api.json="next_run_at")        // RFC3339；空=未计算
    9: string last_run_at           (api.json="last_run_at")
    10: string last_status          (api.json="last_status")        // success|failed|partial（空=从未运行）
    11: string last_error           (api.json="last_error")
    12: i32 last_scanned            (api.json="last_scanned")
    13: i32 last_dispatched         (api.json="last_dispatched")
    14: string updated_by           (api.json="updated_by")         // 最后保存人（到点以该身份执行）
    15: string created_at           (api.json="created_at")
    16: string updated_at           (api.json="updated_at")
}

struct RequirementTriggerList {
    1: list<RequirementTriggerView> items (api.json="items")
}

struct UpsertRequirementTriggerReq {
    1: string team_id               (api.json="team_id")            // ''=全局（仅 admin）；非空=团队 slug
    2: bool enabled                 (api.json="enabled")
    3: string cron_expr             (api.json="cron_expr")          // 5 字段或 @daily/@every 简语
    4: list<string> statuses        (api.json="statuses")           // open|in_progress；空=open
    5: optional string chain_slug   (api.json="chain_slug")         // 默认模板（可空=仅派发已绑定模板需求）
    6: optional i32 max_dispatch    (api.json="max_dispatch")       // 1..10；缺省 10
}

struct RunRequirementTriggerReq {
    1: i64 id                       (api.path="id")
}

struct DeleteRequirementTriggerReq {
    1: i64 id                       (api.path="id")
}

struct RequirementTriggerDispatchedView {
    1: i64 requirement_id           (api.json="requirement_id")
    2: string title                 (api.json="title")
    3: string chain_slug            (api.json="chain_slug")
    4: string session_id            (api.json="session_id")
}

struct RequirementTriggerRunView {
    1: RequirementTriggerView trigger (api.json="trigger")
    2: i32 scanned                  (api.json="scanned")
    3: i32 dispatched               (api.json="dispatched")
    4: i32 skipped                  (api.json="skipped")
    5: string status                (api.json="status")             // success|failed|partial
    6: string error                 (api.json="error")
    7: list<RequirementTriggerDispatchedView> items (api.json="items")
}
