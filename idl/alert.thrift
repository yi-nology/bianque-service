// alert.thrift — 告警域契约：外部告警 webhook 接入（Alertmanager 兼容格式）。
// A2 告警驱动面（spec 2026-09-14-aiops-uplift-design §2）：告警→会话走 SessionSvc.Create
// 同一治理链（零旁路）；fingerprint 幂等 + 风暴合并窗口；token 鉴权（未配置=端点 403）。

struct AlertWebhookReq {
    1: string source               (api.json="source")         // 告警源标识（alertmanager|nightingale|zabbix|…；空=unknown）
    2: required string fingerprint (api.json="fingerprint")    // 告警指纹（幂等锚点；同指纹活跃会话复用不重开）
    3: string severity             (api.json="severity")       // critical|warning|info（空=warning）
    4: string title                (api.json="title")          // 告警标题（入会话 input 首行）
    5: map<string, string> labels  (api.json="labels")         // labels.host → 目标机（空=localhost）
    6: map<string, string> annotations (api.json="annotations") // description/runbook_url 等随 input 下发
    7: string starts_at            (api.json="starts_at")      // RFC3339 告警开始时刻；空=服务端取当前
    8: string callback_url         (api.json="callback_url")   // 可选；会话终态回推 POST JSON（轻量回写，有损不阻塞）
}

struct AlertWebhookView {
    1: string session_id           (api.json="session_id")
    2: bool deduped                (api.json="deduped")   // true=同指纹+starts_at 已建会话，复用未重开
    3: bool merged                 (api.json="merged")    // true=命中风暴合并窗口，注入既有会话
}

// ── 告警→链/团队路由规则（批次一百一十二 DB 化管理面）：conf chain_routes 降级一次性
// 幂等 seed（origin=conf），控制台单源增删改启停；命中路由的 team_id 决定告警产出
// 会话团队归属（入口挂团收官）；chain 空=纯挂团路由。写面守卫同入口平面（admin 全局/
// 成员本队）。──

struct AlertRouteView {
    1: i64 id                    (api.json="id")
    2: string name               (api.json="name")
    3: string severity           (api.json="severity")     // 空=任意档
    4: string source             (api.json="source")       // 空=任意源
    5: string labels             (api.json="labels")       // JSON map 全键值命中
    6: string chain              (api.json="chain")        // 空=纯挂团路由
    7: string team_id            (api.json="team_id")      // 命中路由的产出会话归属团队
    8: bool enabled              (api.json="enabled")
    9: string origin             (api.json="origin")       // conf|user
    10: string created_by        (api.json="created_by")
    11: string created_at        (api.json="created_at")
    12: string updated_at        (api.json="updated_at")
}

struct AlertRouteList {
    1: list<AlertRouteView> items (api.json="items")
}

struct AlertRouteSaveReq {
    1: string name               (api.json="name")
    2: string severity           (api.json="severity")
    3: string source             (api.json="source")
    4: string labels             (api.json="labels")
    5: string chain              (api.json="chain")
    6: string team_id            (api.json="team_id")      // 空=全局（仅 admin）
    7: optional bool enabled     (api.json="enabled")
}

struct AlertRouteUpdateReq {
    1: required i64 id           (api.path="id")
    2: string name               (api.json="name")
    3: string severity           (api.json="severity")
    4: string source             (api.json="source")
    5: string labels             (api.json="labels")
    6: string chain              (api.json="chain")
    7: string team_id            (api.json="team_id")      // 空=改回全局（仅 admin 可为）
    8: optional bool enabled     (api.json="enabled")
}

struct AlertRouteIDReq {
    1: required i64 id           (api.path="id")
}

struct AlertRouteEnabledReq {
    1: required i64 id           (api.path="id")
    2: required bool enabled     (api.json="enabled")
}
