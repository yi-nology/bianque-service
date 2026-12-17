// chain.thrift — 诊断链模板域契约（spec 2026-09-18-chain-v2-workflow §7；包名=文件名，
// 见 bianque.thrift 头注）。自定义链=可派发不可路由：DB 模板 + 引擎视图合并，三入口触发
//（手动 run / automation entry=chain / 告警 labels["chain"]）。

struct CreateChainReq {
    1: string slug        (api.json="slug")         // ^workflow/custom/[a-z0-9-]+$，全局唯一
    2: string name        (api.json="name")         // 人读名；空=取 slug
    3: string description (api.json="description")
    4: string spec_yaml   (api.json="spec_yaml")    // agents.ChainDef 的 YAML 文本（前端编辑面）
    5: string team_id     (api.json="team_id")      // 团队作用域（批次一百一十六；空=全局仅 admin，非空须本队成员）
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
    11: string team_id    (api.json="team_id")   // 团队作用域（批次一百一十六；空=全局）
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

struct ChainRunsReq {
    1: optional string slug (api.json="slug") // 链 slug（链会话 pinned_expert 查询键；缺省/空串=全工作流运行统一视图，批次一百七十四）
    2: i32 limit            (api.json="limit") // 缺省 20，上限 100
    3: i32 offset           (api.json="offset") // 分页偏移（缺省 0；按 id 倒序的稳定游标位）
    4: optional string status (api.json="status") // 状态筛选（空/缺省=全部；支持逗号分隔多值，如 failed,timed_out）
    5: optional string q (api.json="q") // 搜索：标题/会话号/工作流 slug/主机（服务端过滤，分页与 total 同口径）
}

struct ChainRunView {
    1: string session_id    (api.json="session_id")
    2: string case_id       (api.json="case_id")
    3: string status        (api.json="status")
    4: string title         (api.json="title")
    5: string host          (api.json="host")
    6: i64 prompt_tokens    (api.json="prompt_tokens")
    7: i64 completion_tokens (api.json="completion_tokens")
    8: i64 llm_calls        (api.json="llm_calls")
    9: double cost_usd      (api.json="cost_usd")
    10: string updated_at   (api.json="updated_at") // RFC3339
    11: string pinned_expert (api.json="pinned_expert") // 所属工作流 slug（批次一百七十四全局运行视图列）
    12: string source        (api.json="source") // 触发来源 Creator（user:<id>/automation:<id>/alerts:webhook，批次一百七十七）
    13: optional i64 cost_unpriced_calls (api.json="cost_unpriced_calls") // #29：未配价调用数
    14: optional string cost_status (api.json="cost_status") // #29：estimated|partial|unknown（空=无调用）
}

struct ChainRunsView {
    1: list<ChainRunView> runs (api.json="runs")
    2: i64 total (api.json="total") // 当前 slug+status 筛选下的总条数（真分页依据）
    3: map<string, i64> status_counts (api.json="status_counts") // 当前 slug 下各状态全量计数（不受 status 筛选影响，供筛选标签）
}

struct ChainNlDraftReq {
    1: required string text (api.json="text") // 自然语言编排描述（≤1000 字；LLM 产草稿 YAML，不落库）
    2: optional string session_id (api.json="session_id") // 批三百零四：评估报告→链草稿预填（非空=报告模式，text 仅作补充指示）
    3: optional string base_yaml (api.json="base_yaml") // 编辑态 AI 修改：现有工作流 YAML（非空=修改模式，输出完整修改稿；不做同名查重）
}

struct ChainNlDraftView {
    1: bool ok            (api.json="ok")      // true=spec_yaml 已过服务端 ValidateSpec 全量校验
    2: string spec_yaml   (api.json="spec_yaml")
    3: list<string> issues (api.json="issues") // ok=false：生成/校验问题清单
    4: string message     (api.json="message")
}

struct ChainPromoteDraftReq {
    1: required string session_id (api.json="session_id") // 待沉淀会话（succeeded 且非模板来源 incident）
}

struct ChainPromoteDraftView {
    1: bool ok             (api.json="ok")          // true=spec_yaml 已过服务端 ValidateSpec 全量校验
    2: string spec_yaml    (api.json="spec_yaml")
    3: string name         (api.json="name")        // 建议名（会话标题派生，画布可改）
    4: string description  (api.json="description") // 建议描述（来源会话派生）
    5: list<string> issues (api.json="issues")      // ok=false：不可沉淀原因清单
    6: string message      (api.json="message")
}

struct ChainValidateReq {
    1: required string slug      (api.json="slug")      // 新建=表单 slug；编辑=模板行 slug
    2: required string spec_yaml (api.json="spec_yaml")
}

struct ChainValidateView {
    1: bool ok                   (api.json="ok")
    2: string outline            (api.json="outline")   // 只读缩进结构（ok=true）
    3: list<string> issues       (api.json="issues")    // 问题清单（ok=false）
}

struct ChainDefGetReq {
    1: required string slug (api.query="slug")     // 包声明链 slug（workflow/ 前缀）
}

struct ChainDefGetView {
    1: string slug      (api.json="slug")
    2: string spec_yaml (api.json="spec_yaml")     // ChainDef YAML 文本；slug 不在包链集合为空串
}

// 变量键表（批次四百二十一）：**下游可引用的产出键**权威表。
//
// 为什么要有这个端点：变量键表此前只有**前端手抄**的一份 ⇒ 与后端实际写入面
// 双向漂移（前端给的键后端不写、后端写的键前端给不出）⇒ 用户在控制台插进去的
// 变量**运行期可能恒为空**。现在由**后端导出**（单一事实源 = agents.GraphVarKeys），
// 控制台消费它 ⇒ 不再手抄。
struct ChainVarKeysView {
    1: map<string,list<string>> node_keys (api.json="node_keys") // 节点类型 → 可引用的产出键
    2: list<string> sys_vars   (api.json="sys_vars")   // 系统变量键（sys.*）
}

struct ChainAlertRouteView {
    1: string severity (api.json="severity")       // 空=任意档
    2: string source   (api.json="source")         // 空=任意源
    3: map<string,string> labels (api.json="labels") // 全部键值命中才算命中
    4: string chain    (api.json="chain")          // 指向的链 slug
    5: string status   (api.json="status")         // enabled|disabled|pack|missing（missing/disabled=命中回落缺省映射）
}

struct ChainAlertRoutesView {
    1: list<ChainAlertRouteView> routes (api.json="routes") // conf 顺序=首条命中生效的优先序
}

struct ChainNodeProbeReq {
    1: required string tool      (api.json="tool")       // server.tool 引用（tool 节点同款）
    2: string args_json          (api.json="args_json")  // 参数 JSON（缺省 {}）
    3: string host               (api.json="host")       // 目标机（缺省本机；工具参数渲染用）
}

struct ChainNodeProbeView {
    1: string output (api.json="output")   // 工具输出或失败/拦截文案（失败也 200 呈现）
}

struct ChainMigrateReq {
    1: required string slug      (api.json="slug")      // 目标 slug（迁移不改 slug，只校验一致）
    2: required string spec_yaml (api.json="spec_yaml") // v2 树模型 spec YAML（迁入）
}

struct ChainMigrateView {
    1: bool migrated (api.json="migrated")       // 是否迁移通过（false=看 issues）
    2: string spec_yaml (api.json="spec_yaml")  // 迁移后的 v3 图模型 YAML（通过时）
    3: list<string> issues (api.json="issues")  // 问题清单（空=迁移通过）
}

// StaleChainImpactView 一条「引用了未注册专家」的已启用链（存量体检项）。
//
// 为什么需要它（2026-10-30 生产实弹）：包级停用 = 整包跳过（专家不注册）
// ⇒ 引用该包专家的已启用链运行期瘫（派发被 Guard 拒，not_allowed）⇒
// 此前**零告警**，直到运行期才爆出来。本视图把「已经处于该状态」的链显性化。
struct StaleChainImpactView {
    1: string slug            (api.json="slug")              // 链模板 slug
    2: string name            (api.json="name")              // 人读名
    3: list<string> missing_experts (api.json="missing_experts") // 引用但未注册的专家
}

struct StaleChainImpactsView {
    1: list<StaleChainImpactView> impacts (api.json="impacts") // 体检结果（空=无受影响链）
}

// ── 工作流版本（M4-B，spec §6.1）──
//
// 草稿保存只写修订行；发布/回滚把目标修订写回运行时读取面（template.Spec）。
// drifted=liveHash(template.Spec) 与已发布修订哈希不等（legacy 直改/DB 手改显形）。
struct ChainRevisionView {
    1: i32 rev                 (api.json="rev")
    2: string hash             (api.json="hash")
    3: string state            (api.json="state")     // draft|published|archived
    4: optional string note    (api.json="note")
    5: optional string created_by (api.json="created_by")
    6: string created_at       (api.json="created_at")
    7: optional string spec_yaml (api.json="spec_yaml") // #9 版本 diff：该修订 YAML 全文（只版本面透出）
}

struct ChainVersionsView {
    1: string chain_id         (api.json="chain_id")
    2: i32 published_rev       (api.json="published_rev")     // 0=从未发布
    3: string live_hash        (api.json="live_hash")
    4: optional string published_hash (api.json="published_hash")
    5: bool drifted            (api.json="drifted")
    6: list<ChainRevisionView> revisions (api.json="revisions")
}

struct ChainVersionsReq {
    1: required string chain_id (api.path="chain_id")
}

struct ChainSaveDraftReq {
    1: required string chain_id (api.path="chain_id")
    2: string spec_yaml         (api.json="spec_yaml")
    3: optional string note     (api.json="note")
}

struct ChainPublishReq {
    1: required string chain_id (api.path="chain_id")
    2: optional i32 rev         (api.json="rev")       // 缺省=最新修订
}

struct ChainRollbackReq {
    1: required string chain_id (api.path="chain_id")
    2: i32 rev                  (api.json="rev")       // 必填（回滚目标）
}

