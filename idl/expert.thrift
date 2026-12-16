// expert.thrift — 专家域契约：名册/启停/技能挂摘/热重载（spec 2026-09-10 §5）
// （拆分自 bianque.thrift；包名=文件名，见 bianque.thrift 头注）。

struct ExpertView {
    1: string slug                (api.json="slug")
    2: string name                (api.json="name")
    3: string pack                (api.json="pack")            // 来源领域包（"_shared"=平台级）
    4: string layer               (api.json="layer")
    5: string kind                (api.json="kind")
    6: string route_priority      (api.json="route_priority")  // 未登记路由为空
    7: string route_group         (api.json="route_group")
    8: list<string> route_keywords (api.json="route_keywords")
    9: list<string> domain        (api.json="domain")
    10: list<string> symptoms     (api.json="symptoms")
    11: string route_desc         (api.json="route_desc")
    12: bool enabled              (api.json="enabled")
    13: bool locked               (api.json="locked")          // 基座锁定（页面 403）
    14: map<string, string> extras (api.json="extras")         // ui.yaml extra_fields（卡片增强）
    15: list<ExpertSkillView> skills (api.json="skills")       // 有效技能（页面挂摘 > 文件基座）
    16: list<string> file_skills (api.json="file_skills")      // 文件基座技能名（agent.yaml 原样）
    17: bool overridden (api.json="overridden")                // 是否存在页面挂摘覆盖
    18: list<string> grants (api.json="grants")                // 授予的 MCP server（血缘：专家→server）
    19: i64 runs               (api.json="runs")               // 能力画像：历史执行量（bq_case_step 聚合；0=无数据）
    20: double success_rate    (api.json="success_rate")       // 能力画像：成功率 0~1（无数据=0，前端显示 —）
    21: list<string> chain_refs (api.json="chain_refs")         // 引用本专家的链 slug（包链+启用自定义链；反向血缘）
    22: list<ExpertGrantView> grant_tools (api.json="grant_tools") // 工具级授权明细（批次三百二十五：server 粒度 grants 的白名单展开）
}

// 专家工具级授权明细（批次三百二十五，对标缺口收口）：agent.yaml tools 的 allow
// 白名单此前页面零可见——grants 只到 server 粒度，用户无法从专家侧知道「具体能用
// 哪些工具」。unlimited 显式位=allow 空（该 server 全部工具），前端免猜空列表语义。
struct ExpertGrantView {
    1: string server      (api.json="server")
    2: list<string> tools (api.json="tools")     // allow 白名单（空=全部工具）
    3: bool unlimited     (api.json="unlimited") // allow 空=全部工具
}

struct ExpertSkillView {
    1: string name        (api.json="name")
    2: string description (api.json="description")
    3: string version     (api.json="version")      // SemVer；缺省 0.0.0
    4: string maturity    (api.json="maturity")     // experimental|stable|frozen|deprecated
    5: string version_required (api.json="version_required") // 文件基座声明的 semver 区间（空=无约束）
    6: bool optional      (api.json="optional")     // 文件基座 optional 引用（缺失警告降级）
    7: list<string> provides (api.json="provides")  // 能力标签（仅登记/展示）
}

struct ListExpertsView {
    1: list<ExpertView> experts   (api.json="experts")
    2: list<string> groups        (api.json="groups")          // route_group 分组清单
    3: list<ExpertSkillView> all_skills (api.json="all_skills") // 全库技能清单（页面挂摘选择器）
}

struct SetExpertSkillsReq {
    1: string slug                (api.json="slug")
    2: list<string> skills        (api.json="skills")          // 覆盖集（跨包自由组合）
    3: bool reset                 (api.json="reset")           // true=清除覆盖回文件基座
}

struct ExpertSkillsView {
    1: string slug                (api.json="slug")
    2: list<string> skills        (api.json="skills")
    3: bool overridden            (api.json="overridden")
}

struct SetExpertEnabledReq {
    1: string slug                (api.json="slug")   // 两段式 slug（如 specialists/io-analysis），放 body 避免路径参数段数问题
    2: bool enabled               (api.json="enabled")
}

struct ExpertToggleView {
    1: string slug                (api.json="slug")
    2: bool enabled               (api.json="enabled")
}

struct ReloadImpactView {
    1: string type          (api.json="type")   // skill_version_changed|skill_maturity_changed|deprecation|tools_changed|refs_changed
    2: string skill         (api.json="skill")
    3: string expert        (api.json="expert")
    4: string server        (api.json="server")
    5: string from          (api.json="from")
    6: string to            (api.json="to")
    7: list<string> used_by (api.json="used_by")
    8: list<string> tools_added   (api.json="tools_added")
    9: list<string> tools_removed (api.json="tools_removed")
}

struct ReloadExpertsView {
    1: i32 expert_count           (api.json="expert_count")
    2: list<string> warnings      (api.json="warnings")        // 跨层重复词等非致命警告
    3: list<ReloadImpactView> impact (api.json="impact")        // 结构化影响面（相对进程内上一份血缘）
}

// ── 灵魂只读透出（批次二百三十五「灵魂设定」：会话页答主卡展示「在跟谁说话」）──

struct GetExpertSoulReq {
    1: string slug                (api.query="slug")  // 两段式 slug（query 传递，避免路径参数段数冲突）
}

struct ExpertSoulView {
    1: string slug                (api.json="slug")
    2: string name                (api.json="name")
    3: string soul                (api.json="soul")        // 平台灵魂段（引擎级全专家共享一段；包可覆盖）
    4: string prompt              (api.json="prompt")      // 专家角色 prompt 全文（kind=llm 才有；engine/flow 类为空）
    5: string route_desc          (api.json="route_desc")  // 路由描述一句话（未登记为空）
}

// ── 专家创建（批次四百六十三「一句话创建资产」）──
//
// 与 SetExpertEnabled/SetExpertSkills（改既有专家）分立：那是**改**，这是**建**——
// 建专家要落 agent.yaml + prompt.md 两个文件并触发 reload，改专家只改注册表。

struct CreateExpertReq {
    1: string pack (api.json="pack")        // 归属领域包（kebab-case 或 _shared）
    2: string dir (api.json="dir")          // 包内目录名（kebab-case；与 agent.yaml 里的 slug 解耦）
    3: string content (api.json="content")  // agent.yaml 全文（含路由段）
    4: string prompt (api.json="prompt")    // prompt.md 全文
}

struct CreateExpertView {
    1: string slug (api.json="slug") // 落盘后专家的全局 slug
    2: string path (api.json="path") // 相对 experts 根的落盘路径
}

// ── 角色定义编辑（LoopForge「角色定义」对齐：新建之后可继续改定义与提示词）──
//
// 读写对象 = 角色目录内 agent.yaml + 原提示词文件（prompt_file 不可改指向）。
// 平台治理平铺定义（_shared/*.yaml）、基座锁定与非 LLM 角色不可编辑（editable=false +
// editable_reason 说明原因）。

struct GetExpertContentReq {
    1: string slug (api.query="slug") // 两段式 slug（query 传递，避免路径参数段数冲突）
}

struct ExpertContentView {
    1: string slug                (api.json="slug")
    2: string name                (api.json="name")
    3: string pack                (api.json="pack")
    4: string dir                 (api.json="dir")
    5: string content             (api.json="content")       // agent.yaml 全文
    6: string prompt              (api.json="prompt")        // 角色提示词全文
    7: bool editable              (api.json="editable")
    8: string editable_reason     (api.json="editable_reason") // 不可编辑原因（空=可编辑）
}

struct SetExpertContentReq {
    1: string slug    (api.json="slug")
    2: string content (api.json="content") // agent.yaml 全文
    3: string prompt  (api.json="prompt")  // 角色提示词全文
}

struct SetExpertContentView {
    1: string slug (api.json="slug")
    2: string path (api.json="path") // 相对 experts 根的落盘路径
}

// 删除平台级自定义角色（仅 pack=_shared 的 _shared/<dir>；目录移入 _trash 可手工找回）
struct DeleteExpertReq {
    1: string slug (api.json="slug")
}

struct DeleteExpertView {
    1: string slug       (api.json="slug")
    2: string trash_path (api.json="trash_path") // 相对 experts 根的回收路径
}

// ── 角色定义版本历史（编辑保存自动归档旧版本；最多保留 20 个）──

struct GetExpertRevisionsReq {
    1: string slug (api.query="slug")
}

struct ExpertRevisionView {
    1: string id         (api.json="id")
    2: string created_at (api.json="created_at")
    3: string content    (api.json="content") // 该版本 agent.yaml 全文
    4: string prompt     (api.json="prompt")  // 该版本提示词全文
}

struct ExpertRevisionsView {
    1: string slug                          (api.json="slug")
    2: list<ExpertRevisionView> revisions   (api.json="revisions") // 新→旧
}
