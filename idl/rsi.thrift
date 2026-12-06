// rsi.thrift -- RSI 进化生命周期 wire 契约（M5-C2，spec §7.3）。
//
// 状态机：proposed → drafting → verifying → trial → published ↔ observing →
// rolled_back / cancelled（verifying 失败可回 drafting）。推进必填闸：
//   → verifying 需 draft_ref；→ trial 需 verify_eval_run_id（复用 evals 回放）；
//   → published 需 published_version + live_hash（drift 判定锚）；→ rolled_back 需原因。
// 治理面：全端点 admin-only。

struct RSITaskView {
    1: i64 id                       (api.json="id")
    2: string title                 (api.json="title")
    3: string problem               (api.json="problem")
    4: string target_kind           (api.json="target_kind")   // expert|skill|chain
    5: string target_ref            (api.json="target_ref")
    6: optional string draft_ref    (api.json="draft_ref")
    7: string state                 (api.json="state")
    8: optional string verify_eval_run_id (api.json="verify_eval_run_id")
    9: optional string trial_scope  (api.json="trial_scope")
    10: optional string published_version (api.json="published_version")
    11: optional string live_hash   (api.json="live_hash")
    12: optional string rollback_reason (api.json="rollback_reason")
    13: optional string created_by  (api.json="created_by")
    14: string created_at           (api.json="created_at")
    15: string updated_at           (api.json="updated_at")
    // 版本核对三态（#21）：match=当前链内容与发布时一致；drifted=已漂移；
    // unknown=非链目标/未发布/查不到（不冒充一致）。
    16: string version_state        (api.json="version_state")
}

struct RSIList {
    1: list<RSITaskView> items (api.json="items")
}

struct GetRSIReq {
    1: i64 task_id (api.path="task_id")
}

struct CreateRSIReq {
    1: string title           (api.json="title")
    2: string problem         (api.json="problem")
    3: string target_kind     (api.json="target_kind")
    4: string target_ref      (api.json="target_ref")
    5: optional string trial_scope (api.json="trial_scope")
}

struct AdvanceRSIReq {
    1: i64 task_id                     (api.path="task_id")
    2: string to                       (api.json="to")
    3: optional string draft_ref       (api.json="draft_ref")
    4: optional string verify_eval_run_id (api.json="verify_eval_run_id")
    5: optional string trial_scope     (api.json="trial_scope")
    6: optional string published_version (api.json="published_version")
    7: optional string live_hash       (api.json="live_hash")
    8: optional string rollback_reason (api.json="rollback_reason")
}

// RSI 状态迁移留痕（#8）：详情抽屉的审计时间线。
struct RSITransitionView {
    1: i64 id               (api.json="id")
    2: string from_state    (api.json="from_state")
    3: string to_state      (api.json="to_state")
    4: string actor         (api.json="actor")
    5: string note          (api.json="note")
    6: string created_at    (api.json="created_at")
}

struct RSITransitionList {
    1: list<RSITransitionView> items (api.json="items")
}

struct ListRSITransitionsReq {
    1: i64 task_id          (api.path="task_id")
}
