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
}

struct ListFeedbackReq {
    1: optional i32 limit  (api.query="limit")   // 默认 50，上限 200
}

struct ListFeedbackView {
    1: list<FeedbackItemView> items (api.json="items")
}
