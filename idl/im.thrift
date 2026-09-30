// im.thrift — IM 入站通道平面（批次八十二，对标 Octop octop-gateway）：通道状态/
// 会话绑定/回环注入与回执。真实通道（飞书 WS 等）经 conf im.channels 配置拉起，
// 回环通道供 e2e 与本地演示。

struct ImChannelStatusView {
    1: string id       (api.json="id")
    2: string kind     (api.json="kind")     // loopback|lark|...
    3: bool running    (api.json="running")
    4: string entry    (api.json="entry")    // 建会话缺省入口
    5: string host     (api.json="host")
    6: string expert   (api.json="expert")   // 空=自动路由
}

struct ImChannelsView {
    1: list<ImChannelStatusView> items (api.json="items")
}

struct ImBindingItemView {
    1: i64 id           (api.json="id")
    2: string bind_key  (api.json="bind_key")   // <channel>:<subject>:<chat_type>
    3: string session_id (api.json="session_id")
    4: string creator   (api.json="creator")    // im:<kind>
    5: string updated_at (api.json="updated_at")
}

struct ImBindingsView {
    1: list<ImBindingItemView> items (api.json="items")
}

struct LoopbackInjectReq {
    1: required string subject (api.json="subject") // 模拟 IM 用户标识
    2: required string text    (api.json="text")    // 发言内容（走诊断全链）
}

struct LoopbackOutboxReq {
    1: optional string subject (api.query="subject") // 空=全部
}

struct LoopbackOutboxView {
    1: list<LoopbackOutboxItemView> items (api.json="items")
}

struct LoopbackOutboxItemView {
    1: string subject   (api.json="subject")
    2: string chat_type (api.json="chat_type")
    3: string text      (api.json="text")
    4: string at        (api.json="at")
}
