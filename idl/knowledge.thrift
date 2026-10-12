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
}

struct KnowledgeDocView {
    1: string name       (api.json="name")        // 文件名（含相对子目录，如 0908-abcd.md）
    2: string path       (api.json="path")        // 相对 knowledge 根（slash 形态；docs/doc/delete 的寻址键）
    3: string source     (api.json="source")      // cases（飞轮归档，含团队归档）|manual（手册/人工）
    4: string title      (api.json="title")       // 首个一级标题或首行（截 80 字）
    5: string group      (api.json="group")       // 知识组键（internal/kbgroup；空=非案例格式）
    6: i64 size_bytes    (api.json="size_bytes")
    7: i64 updated_at    (api.json="updated_at")  // unix 秒
    8: string team_slug  (api.json="team_slug")   // 团队档归属（teams/<slug>/ 路径派生，批次二百三十九；空=global 语料）
}

struct KnowledgeDocListView {
    1: i64 total                        (api.json="total")  // 全量文档数（docs 数组同值；量级 ~10^3 全量直返）
    2: list<KnowledgeDocView> docs      (api.json="docs")   // updated_at 降序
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

struct KnowledgeDocDeleteReq {
    1: string path (api.json="path")  // 相对 knowledge 根（cases/xxx.md 可删）
}

struct KnowledgeDocDeleteView {
    1: string path             (api.json="path")             // 已删路径
    2: bool vector_removed     (api.json="vector_removed")   // 向量面定点删除是否执行（无向量面=false，词料路重扫兜底）
}
