// knowledge.thrift — 知识检索域契约（K2 知识检索 API + 控制台知识页，2026-09-19）。
// 数据源=本机 rag.Local（TF-IDF，零外部依赖；与 platform/knowledge-base agent 工具同源），
// knowledge/cases/ 知识飞轮归档自动进索引（rag.Rescan）。KB 未配置（knowledge.dir 空/不可用）
// 时 enabled=false，前端展示降级说明而非报错。

struct KnowledgeHitView {
    1: string doc     (api.json="doc")     // 文档相对路径（knowledge/ 下）
    2: string snippet (api.json="snippet") // 命中片段（截断）
    3: double score   (api.json="score")   // TF-IDF 相关度
}

struct KnowledgeSearchReq {
    1: string q      (api.query="q")      // 检索词（空=仅返回 enabled/total_docs 元信息）
    2: i64 top_k     (api.query="top_k")  // topK 命中数；0=缺省 8
}

struct KnowledgeSearchView {
    1: bool enabled                    (api.json="enabled")  // 知识库是否可用
    2: i64 total_docs                  (api.json="total_docs") // 索引文档数（enabled 时有效）
    3: list<KnowledgeHitView> hits     (api.json="hits")     // topK 命中（score 降序）
}
