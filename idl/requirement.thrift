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
