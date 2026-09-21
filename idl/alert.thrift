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
