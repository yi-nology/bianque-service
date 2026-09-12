// skill.thrift — 技能域契约：技能名册/注入模式/正文编辑/会话提炼/新建
// （拆分自 bianque.thrift；包名=文件名，见 bianque.thrift 头注）。

struct SkillMcpDepView {
    1: string server        (api.json="server")
    2: list<string> tools   (api.json="tools")
    3: string min_version   (api.json="min_version")  // 对 tool_manifest.version 的契约声明（警告级对账）
}

struct SkillDeprecatedView {
    1: string replaced_by   (api.json="replaced_by")
    2: string remove_after  (api.json="remove_after") // YYYY-MM-DD
}

struct SkillView {
    1: string name        (api.json="name")
    2: string description (api.json="description")
    3: string mode        (api.json="mode")        // static|on_demand
    4: string source      (api.json="source")      // 来源领域包或 _shared
    5: list<string> used_by (api.json="used_by")   // 引用该技能的专家
    6: string version     (api.json="version")
    7: string maturity    (api.json="maturity")
    8: list<SkillMcpDepView> requires_mcp (api.json="requires_mcp")
    9: SkillDeprecatedView deprecated (api.json="deprecated") // 空对象=未弃用
    10: list<string> provides (api.json="provides") // 能力标签（仅登记/展示，不做自动选型）
}

struct ListSkillsView {
    1: list<SkillView> skills (api.json="skills")
}

struct SetSkillModeReq {
    1: string name (api.json="name")
    2: string mode (api.json="mode") // static|on_demand
}

struct SkillModeView {
    1: string name (api.json="name")
    2: string mode (api.json="mode")
}

struct GetSkillContentReq {
    1: string name (api.query="name")
}

struct SkillContentView {
    1: string name        (api.json="name")
    2: string description (api.json="description")
    3: string mode        (api.json="mode")
    4: string body        (api.json="body") // frontmatter 之后的可编辑正文
}

struct SetSkillContentReq {
    1: string name (api.json="name")
    2: string body (api.json="body") // frontmatter 由平台保留，编辑器只提交正文
}

struct DistillSessionReq {
    1: string session_id (api.path="session_id")
}

struct SkillDraftView {
    1: string name        (api.json="name")
    2: string description (api.json="description")
    3: string pack        (api.json="pack")
    4: string content     (api.json="content")
    5: bool   mock        (api.json="mock")   // true = mock 模式确定性占位草稿
}

struct CreateSkillReq {
    1: string pack        (api.json="pack")
    2: string name        (api.json="name")
    3: string description (api.json="description")
    4: string content     (api.json="content")
}

struct CreateSkillView {
    1: string name (api.json="name")
    2: string path (api.json="path")
}
