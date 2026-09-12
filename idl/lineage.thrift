// lineage.thrift — 血缘域契约：装配图焦点查询（完整版规划 Phase C）
// （拆分自 bianque.thrift；包名=文件名，见 bianque.thrift 头注）。

struct GetLineageReq {
    1: string focus (api.query="focus") // 专家 slug / 技能名 / MCP server 名
    2: i32 depth    (api.query="depth") // 邻接跳数（缺省 1，上限 2）
}

struct LineageNodeView {
    1: string kind (api.json="kind") // expert|skill|server
    2: string name (api.json="name")
}

struct LineageEdgeView {
    1: LineageNodeView from     (api.json="from")
    2: LineageNodeView to       (api.json="to")
    3: string relation          (api.json="relation") // skill|grants|requires_mcp
}

struct LineageView {
    1: LineageNodeView focus      (api.json="focus")
    2: list<LineageNodeView> nodes (api.json="nodes")
    3: list<LineageEdgeView> edges (api.json="edges")
}
