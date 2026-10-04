// memory.thrift — 分层记忆平面（批次八十，对标 Octop octop-memory 的事实卡）：
// 会话终稿蒸馏出的稳定事实（患者档案），按主机/集群锚点召回注入诊断与 memory_search
// 工具检索；管理面人工增补/裁决/作废。

struct MemoryAtomView {
    1: i64 id                 (api.json="id")
    2: string subject_kind    (api.json="subject_kind")  // host|cluster
    3: string subject         (api.json="subject")
    4: string assertion       (api.json="assertion")
    5: string quote           (api.json="quote")
    6: string kind            (api.json="kind")          // fact|decision|preference
    7: string importance      (api.json="importance")    // high|medium|low
    8: string status          (api.json="status")        // active|needs_review|superseded|deprecated
    9: i64 superseded_by      (api.json="superseded_by")
    10: string source_case_id (api.json="source_case_id")
    11: string source_session_id (api.json="source_session_id")
    12: string created_by     (api.json="created_by")    // distill|user
    13: i32 hits              (api.json="hits")
    14: string created_at     (api.json="created_at")
    15: string updated_at     (api.json="updated_at")
    16: string team_id        (api.json="team_id")   // 团队维度（批次一百一十五；空=global）
}

struct ListMemoryAtomsReq {
    1: optional string status       (api.query="status")        // active|needs_review|superseded|deprecated，空=全部
    2: optional string subject_kind (api.query="subject_kind")  // host|cluster
    3: optional string subject      (api.query="subject")
    4: optional i32 page            (api.query="page")          // 默认 1
    5: optional i32 size            (api.query="size")          // 默认 20，上限 200
}

struct MemoryAtomListView {
    1: list<MemoryAtomView> items (api.json="items")
    2: i64 total                  (api.json="total")
}

struct CreateMemoryAtomReq {
    1: required string subject_kind (api.json="subject_kind")   // host|cluster
    2: required string subject      (api.json="subject")
    3: required string assertion    (api.json="assertion")
    4: string quote                 (api.json="quote")
    5: string kind                  (api.json="kind")            // 缺省 fact
    6: string importance            (api.json="importance")      // 缺省 medium
    7: string team_id               (api.json="team_id")         // 团队维度（批次一百一十五；空=global，非空须本队成员）
}

struct CreateMemoryAtomView {
    1: i64 id      (api.json="id")
    2: bool created (api.json="created")   // false=同签名幂等命中既有事实卡
}

struct MemorySubjectView {
    1: string subject_kind (api.json="subject_kind")
    2: string subject      (api.json="subject")
    3: i64 active          (api.json="active")
    4: i64 needs_review    (api.json="needs_review")
    5: i64 total           (api.json="total")
    6: string updated_at   (api.json="updated_at")
}

struct MemorySubjectListView {
    1: list<MemorySubjectView> items (api.json="items")
}

struct DeprecateMemoryAtomReq {
    1: required i64 id (api.path="id")
}

struct ResolveMemoryAtomReq {
    1: required i64 id        (api.path="id")
    2: required string action (api.json="action")   // confirm|reject
}

struct MemorySubjectPageReq {
    1: required string kind    (api.path="kind")      // host|cluster
    2: required string subject (api.path="subject")
}

struct MemorySubjectPageView {
    1: string subject_kind (api.json="subject_kind")
    2: string subject      (api.json="subject")
    3: string content      (api.json="content")       // 画像 markdown（空=未生成）
    4: string user_notes   (api.json="user_notes")    // 人工备注（生成永不覆写）
    5: bool mock           (api.json="mock")          // true=mock 占位画像
    6: bool dirty          (api.json="dirty")         // 事实卡已变、画像待更新
    7: string generated_at (api.json="generated_at")  // 空=从未生成
}

struct SaveSubjectNotesReq {
    1: required string kind    (api.path="kind")
    2: required string subject (api.path="subject")
    3: required string notes   (api.json="notes")     // ≤4000 字，空串=清空
}
