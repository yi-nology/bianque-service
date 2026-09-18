// chain.thrift — 诊断链模板域契约（spec 2026-09-18-chain-v2-workflow §7；包名=文件名，
// 见 bianque.thrift 头注）。自定义链=可派发不可路由：DB 模板 + 引擎视图合并，三入口触发
//（手动 run / automation entry=chain / 告警 labels["chain"]）。

struct CreateChainReq {
    1: string slug        (api.json="slug")         // ^workflow/custom/[a-z0-9-]+$，全局唯一
    2: string name        (api.json="name")         // 人读名；空=取 slug
    3: string description (api.json="description")
    4: string spec_yaml   (api.json="spec_yaml")    // agents.ChainDef 的 YAML 文本（前端编辑面）
}

struct UpdateChainReq {
    1: required string chain_id   (api.json="chain_id")
    2: string name        (api.json="name")
    3: string description (api.json="description")
    4: string spec_yaml   (api.json="spec_yaml")    // 全量替换（slug 内嵌一致性校验兜漂移）
}

struct ChainIDReq {
    1: required string chain_id (api.json="chain_id")
}

struct GetChainReq {
    1: required string chain_id (api.query="chain_id")
}

struct SetChainEnabledReq {
    1: required string chain_id (api.json="chain_id")
    2: required bool enabled    (api.json="enabled")
}

struct RunChainReq {
    1: required string chain_id (api.json="chain_id")
    2: required string input    (api.json="input")   // 会话输入（≤8000，同会话规则）
    3: string host              (api.json="host")    // 空=localhost（同会话规则）
}

struct ChainTemplateView {
    1: string id          (api.json="id")
    2: string slug        (api.json="slug")
    3: string name        (api.json="name")
    4: string description (api.json="description")
    5: string spec_yaml   (api.json="spec_yaml")
    6: bool enabled       (api.json="enabled")
    7: i64 node_count     (api.json="node_count")   // 扁平节点总数（含分支内）
    8: string created_by  (api.json="created_by")
    9: string created_at  (api.json="created_at")
    10: string updated_at (api.json="updated_at")
}

struct ListChainsView {
    1: list<ChainTemplateView> chains (api.json="chains")
}

struct CreateChainView {
    1: ChainTemplateView chain (api.json="chain")
}

struct RunChainView {
    1: string session_id (api.json="session_id")   // entry=chain 会话，进度走既有 SSE/轮询
}
