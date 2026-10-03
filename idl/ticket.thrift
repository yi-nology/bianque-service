// ticket.thrift — 工单双向取单管理面（批次一百零二，G8 闭环末段）：定时搜 Jira
// 新工单建会话（机器身份 creator=ticket:<slug>），会话终态后结论评论回写。
// 源行仅 admin 可管；credential_ref 直引 jira 类型凭证实例（同 IM 通道先例）。

struct TicketSourceView {
    1: string slug               (api.json="slug")
    2: string credential_ref     (api.json="credential_ref")
    3: string jql                (api.json="jql")
    4: string entry              (api.json="entry")
    5: string project            (api.json="project")
    6: i32 poll_interval_sec     (api.json="poll_interval_sec")
    7: bool enabled              (api.json="enabled")
    8: string last_poll_at       (api.json="last_poll_at")
    9: string created_by         (api.json="created_by")
    10: string created_at        (api.json="created_at")
    11: string updated_at        (api.json="updated_at")
}

struct TicketSourceList {
    1: list<TicketSourceView> items (api.json="items")
}

struct TicketSourceSaveReq {
    1: required string slug              (api.json="slug")
    2: required string credential_ref    (api.json="credential_ref")
    3: string jql                        (api.json="jql")
    4: string entry                      (api.json="entry")
    5: string project                    (api.json="project")
    6: i32 poll_interval_sec             (api.json="poll_interval_sec")
    7: optional bool enabled             (api.json="enabled")
}

struct TicketSourceUpdateReq {
    1: required string slug              (api.path="slug")
    2: required string credential_ref    (api.json="credential_ref")
    3: string jql                        (api.json="jql")
    4: string entry                      (api.json="entry")
    5: string project                    (api.json="project")
    6: i32 poll_interval_sec             (api.json="poll_interval_sec")
    7: optional bool enabled             (api.json="enabled")
}

struct TicketSlugReq {
    1: required string slug      (api.path="slug")
}

struct TicketEnabledReq {
    1: required string slug      (api.path="slug")
    2: required bool enabled     (api.json="enabled")
}
