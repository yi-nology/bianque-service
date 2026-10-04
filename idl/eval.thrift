// eval.thrift — 评测在线化契约（批次九十七，G5；golden 评测升平台能力）：
// 案例集（TSV 导入与 eval-golden/cases.tsv 同构）→ 运行（逐案顺序回放、真实 LLM
// 消耗额度——admin 面）→ 路由自动判分（期望 slug 宽口径）+ 成本取会话列。
// 结论/证据两维仍为人工（score.md 口径），平台只承载回放+路由+成本自动化部分。

struct EvalSetView {
    1: i64 id           (api.json="id")
    2: string name      (api.json="name")
    3: i32 case_count   (api.json="case_count")
    4: string created_by (api.json="created_by")
    5: string created_at (api.json="created_at")
    6: string team_id   (api.json="team_id")   // 团队作用域（批次一百一十六；空=全局）
}

struct EvalSetList {
    1: list<EvalSetView> items (api.json="items")
}

struct CreateEvalSetReq {
    1: required string name        (api.json="name")
    2: string tsv                  (api.json="tsv")         // 五列 TSV（id/entry/host/input/hint）
    3: string cases_json           (api.json="cases_json")  // JSON 数组（可带 expect_routes）
    4: string team_id              (api.json="team_id")     // 团队作用域（批次一百一十六；空=全局仅 admin，非空须本队成员）
}

struct EvalRunView {
    1: i64 id          (api.json="id")
    2: i64 set_id      (api.json="set_id")
    3: string set_name (api.json="set_name")
    4: string status   (api.json="status")    // running|succeeded|failed|cancelled
    5: i32 total       (api.json="total")
    6: i32 done        (api.json="done")
    7: i32 route_hits  (api.json="route_hits")
    8: string note     (api.json="note")
    9: string created_by (api.json="created_by")
    10: string created_at (api.json="created_at")
    11: string updated_at (api.json="updated_at")
}

struct EvalRunList {
    1: list<EvalRunView> items (api.json="items")
}

struct CreateEvalRunReq {
    1: required i64 set_id (api.json="set_id")
    2: string note         (api.json="note")
}

struct EvalRunIdReq {
    1: required i64 id (api.path="id")
}

struct EvalCaseView {
    1: string case_id            (api.json="case_id")
    2: string entry              (api.json="entry")
    3: string host               (api.json="host")
    4: string session_id         (api.json="session_id")
    5: string status             (api.json="status")
    6: bool route_hit            (api.json="route_hit")
    7: i64 prompt_tokens         (api.json="prompt_tokens")
    8: i64 completion_tokens     (api.json="completion_tokens")
    9: i64 llm_calls             (api.json="llm_calls")
    10: double cost_usd          (api.json="cost_usd")
    11: string error             (api.json="error")
}

struct EvalRunDetail {
    1: EvalRunView run           (api.json="run")
    2: list<EvalCaseView> cases  (api.json="cases")
}
