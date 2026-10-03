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
    7: bool enabled    (api.json="enabled")              // 批次九十三：DB 行启用态（fixed 常驻恒 true）
    8: string group_routing (api.json="group_routing")   // shared(空)|member
    9: string credential_ref (api.json="credential_ref") // 凭证实例名（type=lark）
    10: string source  (api.json="source")   // conf|user|（fixed 空）
    11: string error   (api.json="error")    // 最近启动失败原因（空=无）
    12: bool fixed     (api.json="fixed")    // 回环等常驻调试件（页面只读）
    13: string team_id (api.json="team_id")  // 团队作用域（批次一百零三；空=全局）
}

struct ImChannelSaveReq {
    1: required string slug (api.json="slug")          // 通道实例 id（建后不可改）
    2: required string kind (api.json="kind")          // v1=lark
    3: required bool enabled (api.json="enabled")
    4: string expert (api.json="expert")               // 空=自动路由
    5: string entry (api.json="entry")                 // 缺省 incident
    6: string host (api.json="host")                   // 缺省 localhost
    7: string group_routing (api.json="group_routing") // shared(空)|member
    8: string credential_ref (api.json="credential_ref") // 凭证实例名（type=lark）
    9: string team_id (api.json="team_id")             // 团队作用域（批次一百零三；空=全局，仅 admin）
}

struct ImChannelSlugReq {
    1: required string slug (api.json="slug")
}

struct ImChannelEnabledReq {
    1: required string slug (api.json="slug")
    2: required bool enabled (api.json="enabled")
}

struct ImChannelTestView {
    1: bool ok      (api.json="ok")
    2: string detail (api.json="detail") // 时延或错误文案
}

struct ImChannelsView {
    1: list<ImChannelStatusView> items (api.json="items")
}

struct ImBindingItemView {
    1: i64 id           (api.json="id")
    2: string bind_key  (api.json="bind_key")   // p2p: <channel>:<subject>:p2p；群: <channel>:group:<chat_id>[:<sender>]
    3: string session_id (api.json="session_id")
    4: string creator   (api.json="creator")    // im:<kind>
    5: string updated_at (api.json="updated_at")
    6: string chat_id   (api.json="chat_id")     // 群锚点（批次八十五；p2p 空）
    7: string sender_id (api.json="sender_id")   // member 档成员锚点
    8: string routing_mode (api.json="routing_mode") // ""=p2p | shared | member
}

struct ImBindingsView {
    1: list<ImBindingItemView> items (api.json="items")
}

struct LoopbackInjectReq {
    1: required string subject (api.json="subject") // 模拟 IM 用户标识（group 时=群 id）
    2: required string text    (api.json="text")    // 发言内容（走诊断全链）
    3: string chat_type        (api.json="chat_type")     // p2p（缺省）| group（批次八十五）
    4: string sender           (api.json="sender")        // group 时成员标识（member 路由键）
    5: list<string> attachment_names (api.json="attachment_names") // 合成同名附件（回环自证内容，走真实附件管线）
    6: string channel          (api.json="channel")       // 回环通道 id（空=缺省 loopback；loopback-m=member 路由档）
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


// ── 企微智能机器人回调（批次一百零一）：公开回调面（验签+AES），biz handler 直写
// 加密响应非 JSON 信封（同 alerts webhook 形态）。未配置通道 → 404。──

struct WecomCallbackReq {
    1: required string slug        (api.path="slug")
}

struct WecomCallbackQuery {
    1: string msg_signature (api.query="msg_signature")
    2: string timestamp     (api.query="timestamp")
    3: string nonce         (api.query="nonce")
    4: string echostr       (api.query="echostr")
}
