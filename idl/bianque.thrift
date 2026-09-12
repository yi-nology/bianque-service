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
    18: list<string> grants (api.json="grants")                // 授予的 MCP server（血缘：专家→server）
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

// ── 平台化：技能 / MCP 资产盘点（独立管理页）──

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

struct McpServerView {
    1: string name        (api.json="name")
    2: string command     (api.json="command")
    3: bool enabled       (api.json="enabled")     // 有效状态 = 配置启用 ∧ 运行时未禁用
    4: list<string> tools (api.json="tools")       // 授予关系推导（allow 空=全部工具）
    5: list<string> granted_by (api.json="granted_by")
    6: bool overridden    (api.json="overridden")  // 配置启用但被运行时禁用
    7: list<string> used_by_skills (api.json="used_by_skills") // requires_mcp 反查
    8: string manifest_version (api.json="manifest_version") // tool_manifest 契约版本（无清单为空）
    9: list<string> declared_tools (api.json="declared_tools")     // 清单声明面
    10: list<string> undeclared_tools (api.json="undeclared_tools") // 显式授予但清单未声明（灰色 Tag）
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

// ── 血缘（完整版规划 Phase C：装配图焦点查询）──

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

// ── 凭证平面（spec 2026-09-11-credential-plane-design §10；与 web/src/types/api.ts 一一对应）──

struct FieldDefView {
    1: string name        (api.json="name")
    2: string title       (api.json="title")
    3: string kind        (api.json="kind")       // string|int|bool|enum|secret|secret_multiline|credential_ref
    4: bool required      (api.json="required")
    5: string default_val (api.json="default")     // thrift 保留字规避：wire 名仍为 default
    6: list<string> options (api.json="options")
    7: string placeholder (api.json="placeholder")
    8: string help        (api.json="help")
    9: string ref_type    (api.json="ref_type")    // kind=credential_ref 的目标类型
    10: string mask       (api.json="mask")        // hidden|fingerprint
}

struct CredentialTypeView {
    1: string name     (api.json="name")
    2: string title    (api.json="title")
    3: string maturity (api.json="maturity")
    4: list<FieldDefView> fields (api.json="fields")
    5: bool testable   (api.json="testable")
    6: string category (api.json="category") // credential|connection|service（配置中心分组）
}

struct CredentialView {
    1: string name          (api.json="name")
    2: string type          (api.json="type")
    3: bool enabled         (api.json="enabled")
    4: map<string,string> masked (api.json="masked")   // 掩码视图，永不回明文
    5: list<string> labels  (api.json="labels")
    6: string last_test_at  (api.json="last_test_at")
    7: bool last_test_ok    (api.json="last_test_ok")
    8: bool has_last_test   (api.json="has_last_test")
    9: string last_test_reason (api.json="last_test_reason")
    10: string created_at   (api.json="created_at")
    11: string updated_at   (api.json="updated_at")
    12: list<string> staged_servers (api.json="staged_servers") // 当前装载该凭证的运行中 server
    13: list<string> used_by_packs (api.json="used_by_packs")   // requires_credentials 引用该类型的领域包
}

struct CredentialResyncView {
    1: string server          (api.json="server")
    2: list<string> refs      (api.json="refs")
    3: list<string> staged    (api.json="staged")
    4: list<string> skipped   (api.json="skipped")  // "name(reason)" 形态
}

struct CredentialResyncListView {
    1: list<CredentialResyncView> servers (api.json="servers")
}

struct ListCredentialTypesView {
    1: list<CredentialTypeView> types (api.json="types")
}

struct ListCredentialsView {
    1: list<CredentialView> credentials (api.json="credentials")
}

struct CreateCredentialReq {
    1: string name   (api.json="name")
    2: string type   (api.json="type")
    3: map<string,string> fields (api.json="fields")
    4: list<string> labels (api.json="labels")
}

struct UpdateCredentialReq {
    1: string name   (api.json="name")
    2: map<string,string> fields (api.json="fields") // secret 留空=保持不变
    3: list<string> labels (api.json="labels")
}

struct DeleteCredentialReq {
    1: string name (api.json="name")
}

struct CredentialDeleteView {
    1: string name (api.json="name")
    2: list<string> staged_servers (api.json="staged_servers")
}

struct SetCredentialEnabledReq {
    1: string name    (api.json="name")
    2: bool enabled   (api.json="enabled")
}

struct TestCredentialReq {
    1: string name (api.json="name")
}

struct CredentialTestView {
    1: bool supported (api.json="supported") // 类型未声明测试=false
    2: bool skipped   (api.json="skipped")   // 前置守卫不满足（如 mode=local）
    3: bool ok        (api.json="ok")
    4: string reason  (api.json="reason")
    5: i64 latency_ms (api.json="latency_ms")
}

struct ListAuditReq {
    1: string type_prefix (api.query="type_prefix")
    2: i32 limit          (api.query="limit")
    3: i32 offset         (api.query="offset")
}

struct AuditItemView {
    1: i64 id          (api.json="id")
    2: string type     (api.json="type")
    3: string level    (api.json="level")
    4: string payload  (api.json="payload")   // JSON 字符串直传（信封内已脱敏）
    5: string created_at (api.json="created_at")
}

struct AuditListView {
    1: list<AuditItemView> items (api.json="items")
}

// ── 插件总览（插件化可视化页）──

struct CredentialRequirementView {
    1: string type     (api.json="type")
    2: bool satisfied  (api.json="satisfied")
}

struct McpDepView {
    1: string name        (api.json="name")
    2: string min_version (api.json="min_version")
}

struct PluginView {
    1: string name       (api.json="name")
    2: string dir        (api.json="dir")
    3: string version    (api.json="version")
    4: string description (api.json="description")
    5: i32 api_version   (api.json="api_version")
    6: list<string> experts (api.json="experts")
    7: list<string> skills  (api.json="skills")
    8: list<string> mcp_manifests (api.json="mcp_manifests")
    9: list<string> credential_types (api.json="credential_types")
    10: list<CredentialRequirementView> requires_credentials (api.json="requires_credentials")
    11: list<string> depends_skills (api.json="depends_skills")
    12: list<McpDepView> depends_mcp (api.json="depends_mcp")
    13: list<string> provides_skills (api.json="provides_skills")
    14: list<string> provides_experts (api.json="provides_experts")
    15: string changelog (api.json="changelog")
}

struct ListPluginsView {
    1: list<PluginView> plugins (api.json="plugins")
}


// ─── 自动化（spec 2026-09-11-automation）：到点动作=创建会话，全链复用 ───

struct AutomationSpecReq {
    1: string title          (api.json="title")           // 人读名（建议保留排期原话）
    2: string trigger_type   (api.json="trigger_type")    // cron | run_at
    3: string cron_expr      (api.json="cron_expr")       // 5 字段（分 时 日 月 周）或 @daily/@every 等简语
    4: string run_at         (api.json="run_at")          // RFC3339；trigger_type=run_at 必填
    5: string entry          (api.json="entry")           // incident|patrol|query；空=patrol
    6: string input          (api.json="input")           // 到点会话输入（≤8000）
    7: string host           (api.json="host")            // 空=localhost（同会话规则）
    8: string overlap        (api.json="overlap")         // skip（默认）| parallel
    9: i64 max_runs          (api.json="max_runs")        // 0=无限；达到后自动完结
}

struct UpdateAutomationReq {
    1: required string automation_id (api.json="automation_id")
    2: string title          (api.json="title")
    3: string trigger_type   (api.json="trigger_type")
    4: string cron_expr      (api.json="cron_expr")
    5: string run_at         (api.json="run_at")
    6: string entry          (api.json="entry")
    7: string input          (api.json="input")
    8: string host           (api.json="host")
    9: string overlap        (api.json="overlap")
    10: i64 max_runs         (api.json="max_runs")
}

struct AutomationIDReq {
    1: required string automation_id (api.json="automation_id")
}

struct SetAutomationEnabledReq {
    1: required string automation_id (api.json="automation_id")
    2: required bool enabled (api.json="enabled")
}

struct AutomationRunsReq {
    1: required string automation_id (api.query="automation_id")
    2: optional i64 limit            (api.query="limit")
    3: optional i64 offset           (api.query="offset")
}

struct CronPreviewReq {
    1: required string expr (api.query="expr")
}

struct AutomationView {
    1: string id              (api.json="id")
    2: string title           (api.json="title")
    3: bool enabled           (api.json="enabled")
    4: string trigger_type    (api.json="trigger_type")
    5: string cron_expr       (api.json="cron_expr")
    6: string run_at          (api.json="run_at")           // RFC3339；空=非一次性
    7: string entry           (api.json="entry")
    8: string input           (api.json="input")
    9: string host            (api.json="host")
    10: string overlap        (api.json="overlap")
    11: i64 max_runs          (api.json="max_runs")
    12: i64 run_count         (api.json="run_count")
    13: string status         (api.json="status")           // active | completed
    14: string next_run_at    (api.json="next_run_at")      // RFC3339；完结后为空
    15: string last_run_at    (api.json="last_run_at")
    16: string last_session_id (api.json="last_session_id")
    17: string created_by     (api.json="created_by")
    18: string created_at     (api.json="created_at")
    19: string updated_at     (api.json="updated_at")
}

struct ListAutomationsView {
    1: list<AutomationView> automations (api.json="automations")
}

struct CreateAutomationView {
    1: AutomationView automation (api.json="automation")
}

struct TriggerAutomationView {
    1: string session_id (api.json="session_id")
    2: string case_id    (api.json="case_id")
}

struct AutomationRunView {
    1: i64 id              (api.json="id")
    2: string automation_id (api.json="automation_id")
    3: string fire_ts      (api.json="fire_ts")   // 预约锚点 RFC3339；手动触发为空
    4: bool manual         (api.json="manual")    // 立即执行（无排期锚点）
    5: string status       (api.json="status")    // created|skipped_overlap|failed_enqueue|run_pending
    6: string session_id   (api.json="session_id")
    7: string error        (api.json="error")
    8: string created_at   (api.json="created_at")
}

struct ListAutomationRunsView {
    1: list<AutomationRunView> runs (api.json="runs")
}

struct CronPreviewView {
    1: list<string> times (api.json="times")  // 未来至多 5 次触发（RFC3339）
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

    // 会话提炼 SKILL.md 草稿（只读不落盘；确认后经 CreateSkill 入库）
    SkillDraftView DistillSession(1: DistillSessionReq req) (api.post="/api/v1/sessions/:session_id/distill")

    // 技能新建（写 experts/<pack>/skills/<name>/SKILL.md + 热生效；重名/目录冲突 409）
    CreateSkillView CreateSkill(1: CreateSkillReq req) (api.post="/api/v1/skills")

    // MCP 工具底座清单（配置+授予关系推导工具列+运行时启停态）
    ListMcpView ListMcp() (api.get="/api/v1/mcp")

    // MCP server 运行时启停（派发时工具不可见，Pool 进程不杀；conf 层禁用不可运行时启用）
    McpToggleView SetMcpEnabled(1: SetMcpEnabledReq req) (api.post="/api/v1/mcp/enabled")

    // 血缘焦点查询（装配图邻接子图：谁依赖我 / 我依赖谁；未知焦点 404）
    LineageView GetLineage(1: GetLineageReq req) (api.get="/api/v1/lineage")

    // 凭证类型名册（schema 动态表单数据源）
    ListCredentialTypesView ListCredentialTypes() (api.get="/api/v1/credential-types")

    // 凭证实例名册（掩码视图；任何响应永不回明文）
    ListCredentialsView ListCredentials() (api.get="/api/v1/credentials")

    // 凭证创建（重名 409；未知类型/校验失败 400）
    CredentialView CreateCredential(1: CreateCredentialReq req) (api.post="/api/v1/credentials/create")

    // 凭证更新（secret 留空=保持不变；type 不可改）
    CredentialView UpdateCredential(1: UpdateCredentialReq req) (api.post="/api/v1/credentials/update")

    // 凭证删除（返回删除前装载该凭证的 server 清单，仅提示不阻塞）
    CredentialDeleteView DeleteCredential(1: DeleteCredentialReq req) (api.post="/api/v1/credentials/delete")

    // 凭证启停（staging-at-boot 语义：MCP server 重启后生效）
    CredentialView SetCredentialEnabled(1: SetCredentialEnabledReq req) (api.post="/api/v1/credentials/enabled")

    // 连通性测试（经 MCP 委托；设施不可用 ≠ 凭证坏；未声明测试 supported=false）
    CredentialTestView TestCredential(1: TestCredentialReq req) (api.post="/api/v1/credentials/test")

    // 系统级审计分页（type 前缀过滤；id 倒序；limit≤200 缺省 50）
    AuditListView ListAudit(1: ListAuditReq req) (api.get="/api/v1/audit")

    // 凭证重物化（P2-④）：staging 即时重写（ssh 类消费端每次建连重读=即时生效；
    // env 路径绑定型如 kubeconfig 仍需进程重启）
    CredentialResyncListView ResyncCredentials() (api.post="/api/v1/credentials/resync")

    // 插件总览（领域包=插件）：组成聚合 + 环境前提满足态（只读）
    ListPluginsView ListPlugins() (api.get="/api/v1/plugins")
    // ─── 自动化（spec 2026-09-11-automation）───
    // 规则名册（新建在前）
    ListAutomationsView ListAutomations() (api.get="/api/v1/automations")

    // 创建自动化（配额超限 409；cron 非法 400 带解析错误）
    CreateAutomationView CreateAutomation(1: AutomationSpecReq req) (api.post="/api/v1/automations/create")

    // 更新（稀疏：携带字段才覆盖；触发面变更即重算锚点）
    AutomationView UpdateAutomation(1: UpdateAutomationReq req) (api.post="/api/v1/automations/update")

    // 启停（停用不删；已挂任务到点自愈丢弃）
    AutomationView SetAutomationEnabled(1: SetAutomationEnabledReq req) (api.post="/api/v1/automations/enabled")

    // 删除（硬删规则，run 历史保留）
    EmptyResp DeleteAutomation(1: AutomationIDReq req) (api.post="/api/v1/automations/delete")

    // 立即执行（人工显式触发：不受重叠 skip 约束、不消耗 max_runs、不动排期）
    TriggerAutomationView TriggerAutomation(1: AutomationIDReq req) (api.post="/api/v1/automations/trigger")

    // 运行历史分页（limit≤200 缺省 50，对齐 ListAudit）
    ListAutomationRunsView ListAutomationRuns(1: AutomationRunsReq req) (api.get="/api/v1/automations/runs")

    // cron 预览（未来至多 5 次触发时刻）
    CronPreviewView PreviewAutomationCron(1: CronPreviewReq req) (api.get="/api/v1/automations/preview")
}
