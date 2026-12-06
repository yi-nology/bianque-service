// knowledge.thrift — 知识检索域契约（K2 知识检索 API + 控制台知识页，2026-09-19）。
// 数据源=rag 后端（local=TF-IDF 零依赖 / hybrid=milvus 向量+TF-IDF RRF / milvus，rag.backend
// 选择；与 platform/knowledge-base agent 工具同源），knowledge/cases/ 知识飞轮归档自动进
// 索引（rag.Rescan）。KB 未配置（knowledge.dir 空/不可用）时 enabled=false，前端展示降级
// 说明而非报错。
// 批次二百三十四（行业对标 Dify/FastGPT/RAGFlow 文档管理面）：状态显形（KnowledgeStatus）
// + 文档管理（docs/doc 列表/预览/新建/删除，文件级幂等索引）。

struct KnowledgeHitView {
    1: string doc     (api.json="doc")     // 文档相对路径（knowledge/ 下）
    2: string snippet (api.json="snippet") // 命中片段（截断）
    3: double score   (api.json="score")   // 相关度（后端相关：TF-IDF 原始分 / hybrid RRF 融合分，跨后端不可横比）
    4: string heading (api.json="heading") // 命中块所属章节标题（空=文档无标题结构）
    5: string pack    (api.json="pack")    // 包来源（packs/<pack>/ 派生；空=非包知识）
}

struct KnowledgeSearchReq {
    1: string q      (api.query="q")      // 检索词（空=仅返回 enabled/total_docs 元信息）
    2: i64 top_k     (api.query="top_k")  // topK 命中数；0=缺省 8
    3: optional string mode (api.query="mode") // 检索路（批三百一十五 R10 对拍）：hybrid（缺省）| vector | keyword
}

struct KnowledgeSearchView {
    1: bool enabled                    (api.json="enabled")  // 知识库是否可用
    2: i64 total_docs                  (api.json="total_docs") // 索引文档数（enabled 时有效）
    3: list<KnowledgeHitView> hits     (api.json="hits")     // topK 命中（score 降序）
    4: optional string mode_used       (api.json="mode_used") // 实际检索路（降级不冒充——请求 vector 但向量面缺席=回显实有路）
}

// 知识库运行形态与规模元信息（批次二百三十四状态显形面；行业对标 Dify 知识库设置+
// FastGPT 训练状态的最小集——后端形态/向量面配置/语料构成/飞轮治理）
struct KnowledgeStatusView {
    1: bool enabled                (api.json="enabled")          // 检索面是否可用（KB 非 nil）
    2: string backend              (api.json="backend")          // local|hybrid|milvus|disabled
    3: string embedding_model      (api.json="embedding_model")  // 向量面 embedding 模型（local=空）
    4: i32 embedding_dim           (api.json="embedding_dim")    // 向量维度（0=未配）
    5: i64 total_docs              (api.json="total_docs")       // 索引文档总数（.md/.markdown）
    6: i64 cases_docs              (api.json="cases_docs")       // 飞轮归档案例数（cases/ 下）
    7: i64 manual_docs             (api.json="manual_docs")      // 手册类文档数（cases/ 外）
    8: i64 group_count             (api.json="group_count")      // 知识组数（组键单源 internal/kbgroup，仅案例文档参与）
    9: i32 flywheel_cap            (api.json="flywheel_cap")     // 飞轮同组饱和上限（0=关闭去重）
    10: string dir                 (api.json="dir")              // 知识目录（相对工作目录）
    11: i64 pack_docs              (api.json="pack_docs")        // 包知识文档数（packs/<pack>/ 下）
}

struct KnowledgeDocView {
    1: string name       (api.json="name")        // 文件名（含相对子目录，如 0908-abcd.md）
    2: string path       (api.json="path")        // 相对 knowledge 根（slash 形态；docs/doc/delete 的寻址键）
    3: string source     (api.json="source")      // cases（飞轮归档，含团队归档）|manual（手册/人工）|pack（包知识）
    4: string title      (api.json="title")       // 首个一级标题或首行（截 80 字）
    5: string group      (api.json="group")       // 知识组键（internal/kbgroup；空=非案例格式）
    6: i64 size_bytes    (api.json="size_bytes")
    7: i64 updated_at    (api.json="updated_at")  // unix 秒
    8: string team_slug  (api.json="team_slug")   // 团队档归属（teams/<slug>/ 路径派生，批次二百三十九；空=global 语料）
    9: string pack       (api.json="pack")        // 包来源（source=pack 时非空）
}

struct KnowledgeDocListView {
    1: i64 total                        (api.json="total")  // 文档总数（筛选后；docs 数组是当页子集）
    2: list<KnowledgeDocView> docs      (api.json="docs")   // updated_at 降序
}

// 知识文档清单查询参数（批次四百四十九：补分页——生产语料已长到 5998 篇，
// 全量直返实测 5.5s/1.4MB ⇒ 文档管理页实际不可用；YAGNI 的「量级 ~10^3」假设已失效）。
struct KnowledgeDocListReq {
    1: i32 page    (api.query="page")    // 页码（1 起；0=缺省=不分页，全量直返，兼容旧调用）
    2: i32 page_size (api.query="page_size") // 每页条数（0=缺省 50）
    3: string filter (api.query="filter")  // 过滤词（名称/标题/组键；服务端过滤——5998 篇前端过滤要全量下载）
    4: string team_slug (api.query="team_slug") // 团队档过滤（空=不限；团队详情抽屉用——否则要全量下载再本地筛）
}

struct KnowledgeDocQueryReq {
    1: string path (api.query="path")  // 相对 knowledge 根（穿越校验后端做）
}

struct KnowledgeDocContentView {
    1: string name        (api.json="name")         // 文件名
    2: string path        (api.json="path")
    3: string content     (api.json="content")      // 全文（超 256KB 截断标注）
    4: i32 chunk_count    (api.json="chunk_count")  // 切块数（标题状态机只读预览，与索引侧同源）
    5: list<string> chunks (api.json="chunks")      // 切块预览（每块截 300 字；heading 前缀【】标注）
}

struct KnowledgeDocCreateReq {
    1: string name     (api.json="name")      // 文件名（.md 缺省自动补；禁止路径分隔符）
    2: string content  (api.json="content")   // markdown 全文（粘贴或前端读本地文件）
    3: string team_slug (api.json="team_slug") // 团队档目标目录（空=knowledge 根全局档；批次二百三十九：非 admin 须为本队 owner，全局档恒 admin）
}

// 编辑知识文档（LoopForge 知识页对齐）：路径不变、正文全量替换；写盘后定点重建
// 该文件向量+词料路（milvus DeleteFile → IndexFiles 单文件增量；纯 local 全量 Rescan）。
struct KnowledgeDocUpdateReq {
    1: string path    (api.json="path")     // 相对 knowledge 根（寻址键，不可改）
    2: string content (api.json="content")  // 替换后的 markdown 全文（空=拒绝）
}

struct KnowledgeDocDeleteReq {
    1: string path (api.json="path")  // 相对 knowledge 根（cases/xxx.md 可删）
}

struct KnowledgeDocDeleteView {
    1: string path             (api.json="path")             // 已删路径
    2: bool vector_removed     (api.json="vector_removed")   // 向量面定点删除是否执行（无向量面=false，词料路重扫兜底）
}

// ---------------------------------------------------------------------------
// 批次四百四十九：知识平面治理闭环（A1 检索观测 / A2 知识组治理台 / A3 案例提升）
// ---------------------------------------------------------------------------

// 检索观测查询参数。
struct KnowledgeInsightsReq {
    1: i32 days (api.query="days") // 统计窗口天数（0=缺省 7；上限 30）
}

// 检索观测总览（设计稿 KNOWLEDGE_PLANE_P2_DESIGN_20261008.md A1）：
// 数据源=bq_event 中 tool=search_knowledge 的调用对（tool_call 存 query，
// tool_result 按 call_id 配对存结果文本）。现算（量级 ~10^3 事件，不做汇总表）。
struct KnowledgeInsightsView {
    1: i64 total_calls                      (api.json="total_calls")   // 窗口内检索调用数
    2: i64 zero_hit_calls                   (api.json="zero_hit_calls")// 零命中调用数（配对结果为空串）
    3: list<KnowledgeDocHeatView> doc_heat (api.json="doc_heat")     // 文档热度榜（被引用次数降序）
    4: list<KnowledgeZeroHitView> zero_hit_queries (api.json="zero_hit_queries") // 零命中查询榜
    5: list<KnowledgeTrendView> trend      (api.json="trend")         // 检索趋势（按周，时间升序）
    6: i32 window_days                      (api.json="window_days")   // 实际统计窗口天数
    7: i64 unpaired                         (api.json="unpaired")      // 未配到结果的调用数（工具异常/超时；≠零命中）
}

// 文档热度条目（被 agent 引用次数——「手册 vs 案例谁真在被用」的证据面）。
struct KnowledgeDocHeatView {
    1: string doc      (api.json="doc")       // 文档相对路径（knowledge 根下）
    2: i64 hits        (api.json="hits")      // 被引用次数
    3: string last_at  (api.json="last_at")   // 最近一次被引用时刻（RFC3339）
}

// 零命中查询条目（语料缺口清单：用户在问什么而库里没有）。
struct KnowledgeZeroHitView {
    1: string query    (api.json="query")     // 检索词原文（落库时已过出口脱敏）
    2: i64 count       (api.json="count")     // 零命中次数
    3: string last_at  (api.json="last_at")   // 最近一次时刻（RFC3339）
}

// 检索趋势点（一周）。
struct KnowledgeTrendView {
    1: string week      (api.json="week")     // 周起始日（YYYY-MM-DD，周一为首日）
    2: i64 calls        (api.json="calls")    // 该周检索调用数
    3: i64 zero_hits    (api.json="zero_hits")// 该周零命中数
}

// 知识组治理台（A2）：组视图。组键语义单源 internal/kbgroup（与飞轮饱和闸同口径）。
struct KnowledgeGroupView {
    1: string key        (api.json="key")         // 组键（归一化：去空白+小写）
    2: string title      (api.json="title")       // 组内最新案例的标题
    3: i32 cases         (api.json="cases")       // 组内案例数
    4: i32 cap           (api.json="cap")         // 飞轮同组饱和上限（0=闸关闭）
    5: bool saturated    (api.json="saturated")   // 是否已达/超上限（闸会拦截新归档）
    6: i32 redundant     (api.json="redundant")   // 可折叠数（保最新一条后应删的数量）
    7: string last_at    (api.json="last_at")     // 最近更新时刻（RFC3339）
    8: list<KnowledgeGroupDocView> docs (api.json="docs") // 组内案例（updated_at 降序）
}

// 组内一份案例文档。
struct KnowledgeGroupDocView {
    1: string path       (api.json="path")       // 相对 knowledge 根（删除面寻址键）
    2: string name       (api.json="name")       // 文件名
    3: string title      (api.json="title")      // 文档标题
    4: i64 updated_at    (api.json="updated_at")  // 更新时间（unix 秒）
    5: string team_slug  (api.json="team_slug")  // 团队档归属（空=global）
}

// 组治理台总览。
struct KnowledgeGroupListView {
    1: list<KnowledgeGroupView> groups (api.json="groups") // 组列表（案例数降序）
    2: i32 total_groups                (api.json="total_groups") // 组总数
    3: i32 total_cases                 (api.json="total_cases")  // 案例文档总数
    4: i32 cap                         (api.json="cap")      // 飞轮同组饱和上限
}

// 组折叠请求（A2 写面）：保最新 keep 条，删其余。
struct KnowledgeGroupCollapseReq {
    1: string group_key (api.json="group_key") // 组键（internal/kbgroup 口径）
    2: i32 keep        (api.json="keep")       // 保留条数（0=缺省 1；至少保留一条）
}

// 组折叠结果。
struct KnowledgeGroupCollapseView {
    1: string group_key    (api.json="group_key")     // 组键
    2: i32 kept            (api.json="kept")          // 保留条数
    3: i32 removed         (api.json="removed")       // 删除条数
    4: list<string> removed_paths (api.json="removed_paths") // 已删路径
    5: bool vector_removed (api.json="vector_removed") // 向量面定点删除是否执行
}

// 案例提升为手册（A3）：复制案例到 knowledge 根成手册（脚手架剥除由服务端做）。
struct KnowledgeDocPromoteReq {
    1: string path    (api.json="path")     // 源案例路径（相对 knowledge 根）
    2: string name    (api.json="name")     // 目标手册名（.md 缺省补；禁止路径分隔符）
    3: string content (api.json="content")  // 手册正文（空=取案例正文剥脚手架）
    4: bool delete_source (api.json="delete_source") // 是否同时删除源案例（默认否）
}

// 案例提升结果。
struct KnowledgeDocPromoteView {
    1: string path         (api.json="path")          // 新建的手册路径
    2: string source       (api.json="source")        // 源案例路径
    3: i32 bytes           (api.json="bytes")         // 落盘字节数
    4: bool source_deleted (api.json="source_deleted") // 源案例是否已删
}

// ---------------------------------------------------------------------------
// M5-D 知识审核流（慢通道）：候选 → 待审 → 批准写回 / 驳回。
//
// 审核对象就是知识文档本身（知识根相对路径 + 全文）；批准复用既有「写盘 + 索引」
// 通道（与 CreateKnowledgeDoc 同语义），驳回只留审计、不触碰知识目录。
// 飞轮治理：knowledge.review_experts 名单内专家/链的归档不直写，转候选队列。
// 权限：提交面=任意登录用户（审的是内容，不是权限）；列表/详情/批准/驳回=admin
// （一期先集中审核，团队长分权后置）。
// ---------------------------------------------------------------------------

struct KnowledgeReviewSubmitReq {
    1: string doc_path (api.json="doc_path") // 目标路径（相对知识根；.md/.markdown；禁 .. 穿越）
    2: string title    (api.json="title")    // 标题（空=取文件名）
    3: string content  (api.json="content")  // 全文（批准时原样落盘）
}

struct KnowledgeReviewQueryReq {
    1: i64 id (api.query="id") // 审核单 ID
}

struct KnowledgeReviewDecisionReq {
    1: i64 id     (api.json="id")   // 审核单 ID
    2: string note (api.json="note") // 审核意见（批准可选；驳回必填）
}

struct KnowledgeReviewListReq {
    1: string status (api.query="status") // pending|approved|rejected|空=全部
    2: i32 limit     (api.query="limit")  // 0=缺省 50（上限 200）
}

struct KnowledgeReviewView {
    1: i64 id            (api.json="id")
    2: string doc_path   (api.json="doc_path")    // 相对知识根的目标路径
    3: string title      (api.json="title")
    4: string status     (api.json="status")      // pending|approved|rejected
    5: string submitted_by (api.json="submitted_by") // 提交人（flywheel=飞轮自动提交）
    6: string reviewed_by  (api.json="reviewed_by")  // 审核人（未审=空）
    7: string note       (api.json="note")        // 审核意见
    8: i64 created_at    (api.json="created_at")  // unix 秒
    9: i64 updated_at    (api.json="updated_at")  // unix 秒
}

// 详情=列表行 + 全文（列表不载荷全文：候选可能上千行）。
struct KnowledgeReviewDetailView {
    1: KnowledgeReviewView review (api.json="review")
    2: string content (api.json="content") // 待写回全文
}

struct KnowledgeReviewListView {
    1: list<KnowledgeReviewView> items (api.json="items") // created_at 降序
    2: i32 total (api.json="total") // 当次返回条数（分页后置）
}
