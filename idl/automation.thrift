// automation.thrift — 自动化域契约（spec 2026-09-11-automation）：到点动作=创建会话，全链复用
// （拆分自 bianque.thrift；包名=文件名，见 bianque.thrift 头注）。

struct AutomationSpecReq {
    1: string title          (api.json="title")           // 人读名（建议保留排期原话）
    2: string trigger_type   (api.json="trigger_type")    // cron | run_at
    3: string cron_expr      (api.json="cron_expr")       // 5 字段（分 时 日 月 周）或 @daily/@every 等简语
    4: string run_at         (api.json="run_at")          // RFC3339；trigger_type=run_at 必填
    5: string entry          (api.json="entry")           // incident|patrol|query；空=patrol
    6: string input          (api.json="input")           // 到点会话输入（≤8000）
    7: string host           (api.json="host")            // 空=localhost（同会话规则）
    8: string overlap        (api.json="overlap")         // skip（默认）| parallel
    9: i64 max_runs          (api.json="max_runs")        // 0=无限；达到后自动完结
    10: string expert_slug   (api.json="expert_slug")     // 绑定执行专家；空=按 entry 自动路由
    11: optional string policy_mode (api.json="policy_mode") // 到点会话执行策略模式 confirm|auto|plan|full；空=conf 缺省档
    12: string cluster       (api.json="cluster")         // K8s 集群目标（=kubeconfig 凭证名）；非空时 host 置空（二态互斥）；须为启用中的凭证
    13: string team_id        (api.json="team_id")         // 团队作用域（批次一百零六；空=全局仅 admin，非空=成员可管本队、产出落团）
}

struct UpdateAutomationReq {
    1: required string automation_id (api.json="automation_id")
    2: string title          (api.json="title")
    3: string trigger_type   (api.json="trigger_type")
    4: string cron_expr      (api.json="cron_expr")
    5: string run_at         (api.json="run_at")
    6: string entry          (api.json="entry")
    7: string input          (api.json="input")
    8: string host           (api.json="host")
    9: string overlap        (api.json="overlap")
    10: i64 max_runs         (api.json="max_runs")
    11: string expert_slug   (api.json="expert_slug")     // 覆盖绑定专家；空=不改（同 host 只覆盖不清空）
    12: optional string policy_mode (api.json="policy_mode") // 覆盖执行策略模式 confirm|auto|plan|full；空=不改
    13: string cluster       (api.json="cluster")         // 覆盖集群目标；空=不改（同 host 只覆盖不清空）；须为启用中的凭证
    14: string team_id        (api.json="team_id")         // 覆盖团队作用域；空=不改（同 host 只覆盖不清空 MVP）
}

struct AutomationIDReq {
    1: required string automation_id (api.json="automation_id")
}

struct SetAutomationEnabledReq {
    1: required string automation_id (api.json="automation_id")
    2: required bool enabled (api.json="enabled")
}

struct AutomationRunsReq {
    1: optional string automation_id (api.query="automation_id") // 缺省/空串=全局簿记模式（可见规则集，批次一百七十四）
    2: optional i64 limit            (api.query="limit")
    3: optional i64 offset           (api.query="offset")
}

struct CronPreviewReq {
    1: required string expr (api.query="expr")
}

struct AutomationNlDraftReq {
    1: required string text (api.json="text") // 自然语言描述（≤500 字；LLM 抽取草稿，不落库）
}

struct AutomationNlDraftView {
    1: bool ok             (api.json="ok")             // false=解析失败（message 带话术）
    2: string title        (api.json="title")
    3: string trigger_type (api.json="trigger_type")   // cron | run_at
    4: string cron_expr    (api.json="cron_expr")      // 5 字段或 @简语；trigger_type=cron 时有效
    5: string run_at       (api.json="run_at")         // RFC3339；trigger_type=run_at 时有效
    6: string entry        (api.json="entry")          // incident|patrol|query|chain（白名单外已回落 patrol）
    7: string input        (api.json="input")          // 到点会话输入（用户原话风格）
    8: string host         (api.json="host")           // 空=localhost
    9: string message      (api.json="message")        // ok=false 失败话术；true 时可带抽取备注
}

struct AutomationView {
    1: string id              (api.json="id")
    2: string title           (api.json="title")
    3: bool enabled           (api.json="enabled")
    4: string trigger_type    (api.json="trigger_type")
    5: string cron_expr       (api.json="cron_expr")
    6: string run_at          (api.json="run_at")           // RFC3339；空=非一次性
    7: string entry           (api.json="entry")
    8: string input           (api.json="input")
    9: string host            (api.json="host")
    10: string overlap        (api.json="overlap")
    11: i64 max_runs          (api.json="max_runs")
    12: i64 run_count         (api.json="run_count")
    13: string status         (api.json="status")           // active | completed
    14: string next_run_at    (api.json="next_run_at")      // RFC3339；完结后为空
    15: string last_run_at    (api.json="last_run_at")
    16: string last_session_id (api.json="last_session_id")
    17: string created_by     (api.json="created_by")
    18: string created_at     (api.json="created_at")
    19: string updated_at     (api.json="updated_at")
    20: string expert_slug   (api.json="expert_slug")     // 绑定执行专家；空=自动路由
    21: string policy_mode   (api.json="policy_mode")     // 执行策略模式；空=confirm
    22: string cluster       (api.json="cluster")         // K8s 集群目标（=kubeconfig 凭证名）；空=主机目标
    23: string team_id        (api.json="team_id")         // 团队作用域（批次一百零六；空=全局）
}

struct ListAutomationsView {
    1: list<AutomationView> automations (api.json="automations")
}

struct CreateAutomationView {
    1: AutomationView automation (api.json="automation")
}

struct TriggerAutomationView {
    1: string session_id (api.json="session_id")
    2: string case_id    (api.json="case_id")
}

struct AutomationRunView {
    1: i64 id              (api.json="id")
    2: string automation_id (api.json="automation_id")
    3: string fire_ts      (api.json="fire_ts")   // 预约锚点 RFC3339；手动触发为空
    4: bool manual         (api.json="manual")    // 立即执行（无排期锚点）
    5: string status       (api.json="status")    // created|skipped_overlap|failed_enqueue|run_pending
    6: string session_id   (api.json="session_id")
    7: string error        (api.json="error")
    8: string created_at   (api.json="created_at")
}

struct ListAutomationRunsView {
    1: list<AutomationRunView> runs (api.json="runs")
}

struct CronPreviewView {
    1: list<string> times (api.json="times")  // 未来至多 5 次触发（RFC3339）
}
