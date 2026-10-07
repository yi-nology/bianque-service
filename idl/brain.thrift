// brain.thrift — 诊断大脑横向参照面（批次二百二十三，P2 参照系拍板项）：
// 脑区分布基线上云（localStorage 每浏览器 ≤20 样本 → 服务端按意图 target 分桶，
// 跨浏览器/跨人可比）+ 会话事件直方图（同类失败对比——脑区映射单源在前端
// utils/brain.ts，后端只回 GROUP BY type 的原始计数，不做解剖语义）。
// 鉴权：登录态（LoggedIn 全局中间件）；样本只有分布计数无载荷内容，部署内共享。

// 基线样本：一个终态会话在其 target 桶内的脑区分布快照（与 REGION_DEFS 对齐的原始计数）。
struct BrainBaselineSample {
    1: string session_id (api.json="session_id")
    2: list<i64> dist    (api.json="dist")
    3: string updated_at (api.json="updated_at") // RFC3339
}

struct GetBrainBaselinesResp {
    1: string target                       (api.json="target")
    2: list<BrainBaselineSample> samples   (api.json="samples") // updated_at 升序，≤20
}

struct SaveBrainBaselineReq {
    1: required string target      (api.json="target")     // 意图分桶键（intent_routed payload.target；前端兜底 'general'）
    2: required string session_id  (api.json="session_id") // upsert 幂等键（同会话重开抽屉不重复累积）
    3: required list<i64> dist     (api.json="dist")       // 与 REGION_DEFS 对齐（9 区）；长度不符 400
}

struct SaveBrainBaselineResp {
    1: i64 samples (api.json="samples") // 桶内当前样本数
}

// 会话事件直方图：GROUP BY type 原始计数（同类失败对比/系统级脑区聚合共用形状）。
struct EventTypeHistogram {
    1: string session_id          (api.json="session_id") // compare 单会话口径；全局聚合为空串
    2: map<string, i64> counts    (api.json="counts")     // 事件类型→条数
}

struct CompareBrainSessionsResp {
    1: list<EventTypeHistogram> sessions (api.json="sessions") // 与请求 ids 等长（无事件/越权=空 counts，不报错不定位）
}

struct GetBrainCompareReq {
    1: string ids (api.query="ids") // 逗号分隔 session_id，≤8 个
}

// 病灶链 AI 叙述（批次二百二十四，用户拍板翻案）：服务端确定性提取事件链（与前端
// 解剖位映射同口径各自维护），LLM 只做话术润色；无链=空 narrative；终态缓存。
struct BrainNarrativeView {
    1: string narrative (api.json="narrative") // 空串=无病灶链不显形
    2: bool cached      (api.json="cached")   // 进程内终态缓存命中（观测面）
}

struct GetBrainNarrativeReq {
    1: string session_id (api.path="session_id")
}
