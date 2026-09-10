// bianque.thrift — API 契约唯一事实源
// 全量生成：本文件 → `make idl-gen`（hz update）→ biz/{model,router,handler} 三层；
// 路由与 model 一律生成物，handler 体手写填肉（hz update 增量追加，不覆盖已有方法体）。
// 例外（体直写）：GET /sessions/:id/events（SSE 流式）、GET /cases/:id/report
// （Markdown 直出）——路由照常生成，仅方法体不经 resp JSON 序列化。

namespace go handlers

// ── 会话视图 ──

struct SessionView {
    1: string session_id          (api.json="session_id")
    2: string case_id             (api.json="case_id")
    3: string owner               (api.json="owner")
    4: string entry               (api.json="entry")
    5: string host                (api.json="host")
    6: string status              (api.json="status")
    7: string current_step        (api.json="current_step")
    8: string title               (api.json="title")
    9: string final_report        (api.json="final_report")
    10: string trace_id           (api.json="trace_id")
    // LLM 用量汇总（llm_usage 事件累加列；明细走 SSE 事件流）
    11: i64 prompt_tokens         (api.json="prompt_tokens")
    12: i64 completion_tokens     (api.json="completion_tokens")
    13: i64 llm_calls             (api.json="llm_calls")
    14: double cost_usd           (api.json="cost_usd")  // 成本估算（conf llm.pricing；未配价=0）
}

struct StepView {
    1: i64 id                     (api.json="id")
    2: string agent_slug          (api.json="agent_slug")
    3: string step_type           (api.json="step_type")
    4: string status              (api.json="status")
    5: string error               (api.json="error")
    6: string report              (api.json="report")  // protocol.Report JSON 串（本步结果；空=未产出）
    // 调用树（DB bq_case_step 已有列，透出给控制台树形渲染；parent=0 表示顶层环节）
    7: i64 parent_step_id         (api.json="parent_step_id")
    8: i32 seq                    (api.json="seq")
    9: i32 depth                  (api.json="depth")
    10: string started_at         (api.json="started_at")   // RFC3339；空=未开始
    11: string finished_at        (api.json="finished_at")  // RFC3339；空=未结束
}

struct SessionDetailView {
    1: SessionView session        (api.json="session")
    2: list<StepView> steps       (api.json="steps")
}

struct SessionSummaryView {
    1: string session_id          (api.json="session_id")
    2: string case_id             (api.json="case_id")
    3: string status              (api.json="status")
    4: string title               (api.json="title")
    5: i64 prompt_tokens          (api.json="prompt_tokens")
    6: i64 completion_tokens      (api.json="completion_tokens")
    7: i64 llm_calls              (api.json="llm_calls")
    8: double cost_usd            (api.json="cost_usd")
    9: string host                (api.json="host")
}

struct ListSessionsView {
    1: list<SessionSummaryView> sessions (api.json="sessions")
}

// ── 会话 ──

struct CreateSessionReq {
    1: string entry               (api.json="entry")
    2: required string input      (api.json="input")
    3: string host                (api.json="host")
}

struct CreateSessionView {
    1: string session_id          (api.json="session_id")
    2: string case_id             (api.json="case_id")
}

struct InjectInputReq {
    1: string session_id          (api.path="session_id")
    2: required string text       (api.json="text")
}

struct InjectInputView {
    1: string session_id          (api.json="session_id")
    2: string status              (api.json="status")
}

struct GetSessionEventsReq {
    1: string session_id          (api.path="session_id")
    2: optional i64 after         (api.query="after")  // SSE 回放游标（上次收到的事件 ID）
}

// ── 审批 ──

struct ApprovalView {
    1: string approval_id         (api.json="approval_id")
    2: string case_id             (api.json="case_id")
    3: string status              (api.json="status")
    4: string request_type        (api.json="request_type")
    5: i64 risk_level             (api.json="risk_level")
    6: string decision_note       (api.json="decision_note")
    // 7-13 控制台审批卡片实际消费面（会话回链、方案详情、过期倒计时、L4 双确认态）
    7: string session_id          (api.json="session_id")
    8: string llm_risk_assessment (api.json="llm_risk_assessment")  // JSON 串（thrift 无透传类型，前端按 string 直读）
    9: string plan_report         (api.json="plan_report")          // JSON 串（protocol.Report 序列化）
    10: string expires_at         (api.json="expires_at")           // RFC3339
    11: optional string l4_first_at (api.json="l4_first_at")        // L4 首次批准时间，未批准为空
    12: string decided_by         (api.json="decided_by")
    13: optional string decided_at  (api.json="decided_at")
}

struct DecideReq {
    1: string approval_id         (api.path="approval_id")
    2: required string decision   (api.json="decision")
    3: string operator            (api.json="operator")  // 已废弃：operator 一律取自 JWT sub claim（D-2 审计身份不可自报）；字段仅为兼容保留
    4: string note                (api.json="note")
    5: string confirm_phrase      (api.json="confirm_phrase")
}

struct DecideView {
    1: string status              (api.json="status")
}

struct GetApprovalReq {
    1: string approval_id         (api.path="approval_id")
}

struct CancelSessionReq {
    1: string session_id          (api.path="session_id")
}

struct CancelSessionView {
    1: string session_id          (api.json="session_id")
    2: string status              (api.json="status")
}

struct GetCaseReportReq {
    1: string case_id             (api.path="case_id")
}

struct EmptyResp {}

struct HostProbeReq {
    1: string host                (api.query="host")
}

struct HostProbeView {
    1: bool available             (api.json="available")  // 探测服务可用（ask-ops 启用且 probe_host 工具可达）
    2: bool local                 (api.json="local")      // host 指向服务本机（采集走本地 subprocess）
    3: bool reachable             (api.json="reachable")  // SSH 可达
    4: string reason              (api.json="reason")     // 不可达/不可用原因（可达为空）
    5: i64 latency_ms             (api.json="latency_ms")
}

// ── 平台化：专家名册/启停/重载（spec 2026-09-10 §5）──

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
}

struct ExpertSkillView {
    1: string name        (api.json="name")
    2: string description (api.json="description")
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

// ── 平台化：技能 / MCP 资产盘点（独立管理页）──

struct SkillView {
    1: string name        (api.json="name")
    2: string description (api.json="description")
    3: string mode        (api.json="mode")        // static|on_demand
    4: string source      (api.json="source")      // 来源领域包或 _shared
    5: list<string> used_by (api.json="used_by")   // 引用该技能的专家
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

struct McpServerView {
    1: string name        (api.json="name")
    2: string command     (api.json="command")
    3: bool enabled       (api.json="enabled")     // 有效状态 = 配置启用 ∧ 运行时未禁用
    4: list<string> tools (api.json="tools")       // 授予关系推导（allow 空=全部工具）
    5: list<string> granted_by (api.json="granted_by")
    6: bool overridden    (api.json="overridden")  // 配置启用但被运行时禁用
}

struct SetMcpEnabledReq {
    1: string name    (api.json="name")
    2: bool enabled   (api.json="enabled")
}

struct McpToggleView {
    1: string name    (api.json="name")
    2: bool enabled   (api.json="enabled")
}

struct ListMcpView {
    1: list<McpServerView> servers (api.json="servers")
}

struct ReloadExpertsView {
    1: i32 expert_count           (api.json="expert_count")
    2: list<string> warnings      (api.json="warnings")        // 跨层重复词等非致命警告
}

service BianqueAPI {
    // 会话列表（最近 20 条）
    ListSessionsView ListSessions() (api.get="/api/v1/sessions")

    // 创建会话（报障/巡检入口）
    CreateSessionView CreateSession(1: CreateSessionReq req) (api.post="/api/v1/sessions")

    // 会话详情（含环节树）
    SessionDetailView GetSession(1: GetSessionEventsReq req) (api.get="/api/v1/sessions/:session_id")

    // 注入输入（多轮续跑；终态会话可重新触发）
    InjectInputView InjectInput(1: InjectInputReq req) (api.post="/api/v1/sessions/:session_id/input")

    // 事件流（SSE 流式——handler 体手写，不经生成 resp 序列化）
    EmptyResp GetSessionEvents(1: GetSessionEventsReq req) (api.get="/api/v1/sessions/:session_id/events")

    // 取消会话（created/running/waiting_approval → cancelled 终态；running 为协作式取消）
    CancelSessionView CancelSession(1: CancelSessionReq req) (api.post="/api/v1/sessions/:session_id/cancel")

    // 审批单详情
    ApprovalView GetApproval(1: GetApprovalReq req) (api.get="/api/v1/approvals/:approval_id")

    // 审批决策（L4 需 confirm_phrase 两次）
    DecideView Decide(1: DecideReq req) (api.post="/api/v1/approvals/:approval_id/decide")

    // 案例报告（Markdown 直出——custom handler 体）
    string GetCaseReport(1: GetCaseReportReq req) (api.get="/api/v1/cases/:case_id/report")

    // 目标机连通性预检（创建会话前；经 ask-ops MCP probe_host，继承 ssh config 别名/跳板语义）
    HostProbeView ProbeHost(1: HostProbeReq req) (api.get="/api/v1/hosts/probe")

    // 专家名册（平台化：领域包元数据+路由元数据+启停态+锁标记）
    ListExpertsView ListExperts() (api.get="/api/v1/experts")

    // 专家启停（基座返回 403；落库+视图原子换+引擎热替换）
    ExpertToggleView SetExpertEnabled(1: SetExpertEnabledReq req) (api.post="/api/v1/experts/enabled")

    // 重扫 experts 目录→全量校验→原子热替换；校验失败 400 带逐条清单，旧视图继续服务
    ReloadExpertsView ReloadExperts() (api.post="/api/v1/experts/reload")

    // 技能挂摘（页面运行时组合专家：覆盖集写 DB，立即生效；reset=true 回文件基座）
    ExpertSkillsView SetExpertSkills(1: SetExpertSkillsReq req) (api.post="/api/v1/experts/skills")

    // 技能名册（独立管理：元数据+mode+来源+被引用专家）
    ListSkillsView ListSkills() (api.get="/api/v1/skills")

    // 技能注入模式切换（写回 SKILL.md frontmatter + 自动重载）
    SkillModeView SetSkillMode(1: SetSkillModeReq req) (api.post="/api/v1/skills/mode")

    // 技能正文查看（frontmatter 元数据单列；编辑器只改正文）
    SkillContentView GetSkillContent(1: GetSkillContentReq req) (api.get="/api/v1/skills/content")

    // 技能正文保存（frontmatter 保留 + 自动 reload 热生效）
    SkillContentView SetSkillContent(1: SetSkillContentReq req) (api.post="/api/v1/skills/content")

    // MCP 工具底座清单（配置+授予关系推导工具列+运行时启停态）
    ListMcpView ListMcp() (api.get="/api/v1/mcp")

    // MCP server 运行时启停（派发时工具不可见，Pool 进程不杀；conf 层禁用不可运行时启用）
    McpToggleView SetMcpEnabled(1: SetMcpEnabledReq req) (api.post="/api/v1/mcp/enabled")
}
