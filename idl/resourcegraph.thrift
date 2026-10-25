// resourcegraph.thrift — 被诊断资源知识图谱域契约（批次四百四十八）
// （拆分自 bianque.thrift；包名=文件名，见 bianque.thrift 头注）。
//
// # 这个面是什么
//
// 「平台诊断过哪些资源（机器/集群）、每个资源被哪些能力（专家）覆盖过」——把诊断
// 行为聚成一张图：节点=被诊断资源 + 用过它们的专家，边=「在这个资源上跑过这个专家」。
// 配套每节点的**大盘信息**（诊断会话数 / 失败数 / 最近一次）。
//
// ⚠️ 与**装配血缘**（/api/v1/lineage）正交：血缘回答「这个专家会什么（装了什么
// 技能/工具）」，本图回答「这个专家在哪些机器上用过」。

struct GetResourceGraphReq {
    1: i32 days (api.query="days") // 统计窗口天数（缺省 7，上限 30）
}

// ResourceGraphNodeView 图谱节点。
struct ResourceGraphNodeView {
    1: string id (api.json="id")                 // 唯一 id（host:<name>/cluster:<name>/agent:<slug>）
    2: string kind (api.json="kind")             // host|cluster|agent
    3: string label (api.json="label")           // 人读标签
    4: i64 sessions (api.json="sessions")        // 关联诊断会话数
    5: i64 failed (api.json="failed")            // 失败数
    6: string last_at (api.json="last_at")       // RFC3339；空=无
}

// ResourceGraphEdgeView 图谱边（资源 → 专家：「在这个资源上跑过这个专家」）。
struct ResourceGraphEdgeView {
    1: string from (api.json="from")
    2: string to (api.json="to")
    3: i64 sessions (api.json="sessions")
    4: i64 failed (api.json="failed")
}

// ResourceGraphView 被诊断资源图谱。
struct ResourceGraphView {
    1: list<ResourceGraphNodeView> nodes (api.json="nodes")
    2: list<ResourceGraphEdgeView> edges (api.json="edges")
    3: i32 window_days (api.json="window_days")   // 统计窗口天数
    4: i64 resources (api.json="resources")      // 被诊断资源数（机器+集群）
    5: i64 sessions (api.json="sessions")        // 窗口内被诊断的会话组合数
    6: bool truncated (api.json="truncated")     // true=因上限截断（还有更多未展示）
}
