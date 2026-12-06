// feedback.thrift — 诊断质量反馈（批次四十七，对标 ZCode feedback 的「现场预填」）：
// 报告卡一键提交（有帮助/有问题+备注），会话/案例/报告快照由服务端补齐，反馈与
// 诊断结果天然可溯源。

struct CreateFeedbackReq {
    1: string session_id   (api.path="session_id")
    2: required string kind (api.json="kind")      // helpful|issue
    3: string comment      (api.json="comment")    // issue 时的具体说明（≤2000 字）
}

struct CreateFeedbackView {
    1: i64 id              (api.json="id")
    2: string session_id   (api.json="session_id")
}

struct FeedbackItemView {
    1: i64 id              (api.json="id")
    2: string session_id   (api.json="session_id")
    3: string case_id      (api.json="case_id")
    4: string creator      (api.json="creator")   // 提交者身份（anon:<cid> 或用户名）
    5: string kind         (api.json="kind")
    6: string comment      (api.json="comment")
    7: string report       (api.json="report")    // 提交时报告首段快照
    8: string created_at   (api.json="created_at")
    // 治理面（0.11.0 LoopForge feedback triage 对齐）
    9: string status        (api.json="status")       // open|resolved|dismissed（空=open 兼容存量）
    10: string assignee     (api.json="assignee")     // 处理人（空=未指派）
    11: string triage_note  (api.json="triage_note")  // 处理备注
    12: string updated_at   (api.json="updated_at")
    13: string snooze_until (api.json="snooze_until") // 稍后处理截止（RFC3339；空=不在稍后）
}

struct TriageFeedbackReq {
    1: i64 id              (api.path="id")
    2: required string status (api.json="status") // open|resolved|dismissed
    3: string assignee     (api.json="assignee")  // 空=清空处理人
    4: string note         (api.json="note")      // 处理备注（空=清空）
    5: optional i32 snooze_hours (api.json="snooze_hours") // >0=稍后 N 小时；0=清除（仅 open 生效）
}

struct ListFeedbackReq {
    1: optional i32 limit  (api.query="limit")   // 默认 50，上限 200
    2: optional string status (api.query="status") // 空=全部；open|snoozed|resolved|dismissed（open 排除稍后）
}

struct ListFeedbackView {
    1: list<FeedbackItemView> items (api.json="items")
}
