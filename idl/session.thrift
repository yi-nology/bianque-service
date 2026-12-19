// session.thrift — 会话域契约：会话/环节视图、创建/注入/取消、事件流、案例报告、目标机预检
// （拆分自 bianque.thrift；包名=文件名，见 bianque.thrift 头注）。

include "approval.thrift"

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
    15: string pinned_expert      (api.json="pinned_expert") // 粘性锚点（绑定专家；空=自动路由）
    16: string policy_mode        (api.json="policy_mode")   // 执行策略模式 confirm|auto|plan|full（空=confirm）
    17: string thinking           (api.json="thinking")      // 会话级思考档位 auto|on|off（空=auto，P2-4）
    18: i32 auto_continues        (api.json="auto_continues") // 已自动续跑轮数（P1-4 预算面展示）
    19: string goal_status        (api.json="goal_status")   // 目标驻留状态 active|paused（空=无目标，P3-1）
    20: i32 goal_iteration        (api.json="goal_iteration")
    21: string cluster            (api.json="cluster")       // K8s 诊断目标集群（=kubeconfig 凭证名；空=非集群目标）
    22: string goal_next_action   (api.json="goal_next_action")
    // 跨轮记忆面（批次三十六）：压缩摘要与保留的近轮结论条数（dialogueHistory 装配同源）
    24: string memory_summary     (api.json="memory_summary") // 历史结论压缩摘要；空=尚未折叠过
    25: i32 memory_pendings       (api.json="memory_pendings") // 保留近轮结论原文条数
    26: string conv_mode          (api.json="conv_mode")  // 对话模式 auto|quick|deep（空=auto，批次四十）
    27: bool target_pending       (api.json="target_pending") // 目标待确认（意图驱动创建反问轮中；前端显示待确认徽标而非误导性 host）
    28: string pending_question   (api.json="pending_question") // 目标反问问题文本（批次一百三十八待确认卡；空=无待确认）
    29: string pending_options    (api.json="pending_options") // 目标反问结构化选项 JSON（[{label,target}]；空=无）
    30: string custom_instruction (api.json="custom_instruction") // 会话级自定义设定（批次二百三十五「灵魂设定」；空=未设置）
    31: optional string team_slug  (api.json="team_slug")  // 团队作用域（批次二百四十前端面透出；空=未挂团）
    32: optional string model_profile (api.json="model_profile") // 会话级选模档案（批次二百五十二；空=平台角色路由）
    33: optional string creator    (api.json="creator")    // 会话创建者身份（批610定时来源徽标；user:<名>=人工/automation:<id>=定时任务/alerts:=告警——同 model.Creator* 前缀族）
    34: optional i64 cost_unpriced_calls (api.json="cost_unpriced_calls") // #29：未配价调用数（>0 ⇒ cost_usd 只是已配价部分）
    35: optional string cost_status (api.json="cost_status") // #29 成本口径：estimated|partial|unknown（空=无 LLM 调用）
    36: optional string project_id (api.json="project_id") // 项目空间归属（0.23；空=未归属）
    37: optional string requirement_id (api.json="requirement_id") // 主需求回链（需求 ID 十进制串；空=未关联；LoopForge 会话主需求对齐）
}

// ── 会话对话模式（批次四十，对标 ZCode runtime_mode）──

struct SetSessionModeReq {
    1: string session_id          (api.path="session_id")
    2: required string mode       (api.json="mode")  // auto|quick|deep
}

struct SetSessionModeView {
    1: string session_id          (api.json="session_id")
    2: string mode                (api.json="mode")
}

// ── 会话级自定义设定（批次二百三十五「灵魂设定」）──

struct SetSessionInstructionReq {
    1: string session_id          (api.path="session_id")
    2: string instruction         (api.json="instruction")  // 自由文本（≤4000 字）；空串=清除
}

struct SetSessionInstructionView {
    1: string session_id          (api.json="session_id")
    2: string custom_instruction  (api.json="custom_instruction")  // 落库后回读值
}

// ── 会话挂/摘团队（批次二百四十前端面；守卫/成员校验/团队日配额在服务层既有实现）──

struct SetSessionTeamReq {
    1: string session_id          (api.path="session_id")
    2: string team_slug           (api.json="team_slug")  // 目标团队（空串=摘除）
}

struct SetSessionTeamView {
    1: string session_id          (api.json="session_id")
    2: string team_slug           (api.json="team_slug")  // 落库后回读值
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

// SessionSnapshotView 首屏快照（批次五百一十 P2）：一次请求给齐渲染所需全部事实，
// 替代「getSession + 审批列表 + 报告」三到四次往返，且**不依赖事件回放**
// （长会话审批事件可能早已被窗口裁掉/从未落库）。
struct SessionSnapshotView {
    1: SessionView session              (api.json="session")
    2: list<StepView> steps             (api.json="steps")
    // 会话内全部审批（不分状态、created_at 升序）。终报不在此重复：
    // session.final_report 已是唯一事实（设计稿 §5.1 的 report_md 字段已勘误删除）。
    3: list<approval.ApprovalView> approvals (api.json="approvals")
    // 增量游标 = 查询时刻该会话最大事件 id（0=尚无事件）。前端以它作 SSE 起点
    // （after=last_event_id）；SSE 是回放式的，故快照之后产生的事件不会丢。
    4: i64 last_event_id (api.json="last_event_id")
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
    10: string updated_at         (api.json="updated_at")  // RFC3339；侧栏会话历史时间分组锚点
    11: string cluster            (api.json="cluster")     // K8s 诊断目标集群（空=非集群目标）
    12: bool target_pending       (api.json="target_pending") // 目标待确认（反问轮中；侧栏显示待确认而非误导性 host）
    13: optional string pending_question (api.json="pending_question") // 目标反问问题文本（批次一百三十八待确认卡）
    14: optional string pending_options   (api.json="pending_options")  // 结构化选项 JSON 串（[{label,target,hint}]，空=无卡）
    15: optional string team_slug (api.json="team_slug")  // 团队作用域（批次二百四十前端面；空=未挂团）
    16: optional string expert_slug (api.json="expert_slug") // 处理本会话的专家（最后环节 agent_slug，与头部专家徽标 fallback 同源；批六四四列表身份位——单机场景 localhost 零信息量，空=尚无环节）
    17: optional bool unread (api.json="unread") // 未读标记（批六四八）：终态落定后没打开过（报告等回看）；运行中恒 false；匿名/鉴权关恒 false
    18: optional i64 cost_unpriced_calls (api.json="cost_unpriced_calls") // #29：未配价调用数
    19: optional string cost_status (api.json="cost_status") // #29：estimated|partial|unknown（空=无调用）
    20: optional string project_id (api.json="project_id") // 项目空间归属（0.23；空=未归属）
}

// MarkSessionReadView 打开即落已读游标（批六四八）的空载荷回包（信封统一，无数据面）。
struct MarkSessionReadView {
}

// PendingTargetOption 目标反问待确认卡选项（批次一百三十八；与引擎 ClarifyOption 同形）。
// 非独立 wire 字段：pending_options 是 JSON 串，本 struct 是其内层 schema（前端 JSON.parse 用）。
struct PendingTargetOption {
    1: string label           (api.json="label")
    2: optional string target (api.json="target")
    3: optional string hint   (api.json="hint")  // 展示辅助提示（批次三百三十：集群凭证标签摘要；消解语义只认 label）
}

// ListSessionsReq 会话列表 keyset 分页请求（批B1；响应形状破坏性变更
// {sessions}→{items, next_cursor}，前端 B3 同窗适配）。
struct ListSessionsReq {
    1: optional string cursor (api.query="cursor") // keyset 游标 base64url(rfc3339nano|id)；空=首页
    2: optional i32 limit     (api.query="limit")  // 缺省 50，上限 200
    3: optional string team   (api.query="team")   // 团队切片（下沉 SQL，见 B2）
    4: optional string project (api.query="project") // 项目切片（0.23；空=全量；"none"=未归属）
}

struct ListSessionsView {
    1: list<SessionSummaryView> items (api.json="items")
    2: string next_cursor             (api.json="next_cursor") // 空串=已尽
}

// ── 会话 ──

struct CreateSessionReq {
    1: string entry               (api.json="entry")
    2: required string input      (api.json="input")
    3: string host                (api.json="host")
    4: string expert_slug         (api.json="expert_slug")  // 显式绑定执行专家；空=自动路由（专家粘性会话）
    5: optional string policy_mode (api.json="policy_mode") // 执行策略模式 confirm|auto|plan|full（空=conf 缺省档；spec 2026-09-14-policy-modes-audit-gate-design）
    6: string cluster             (api.json="cluster")      // K8s 诊断目标集群（=kubeconfig 凭证名；host 与 cluster 二选一）
    7: list<string> file_ids      (api.json="file_ids")     // 随附附件（批次八十三，先传后绑；先 POST /files 拿 id）
    8: string team_slug           (api.json="team_slug")    // 团队作用域（批次九十四；须为创建者所属团队；空=不挂团队）
    9: string custom_instruction  (api.json="custom_instruction") // 会话级自定义设定（批次二百三十五「灵魂设定」；空=未设置）
    10: optional string thinking   (api.json="thinking")     // 新会话思考档（auto|on|off；空=个人偏好/平台缺省；匿名在 anon_force_fast 下强制 off——服务层钳制）
    11: string project_id          (api.json="project_id")   // 项目空间归属（0.23；空=未归属；非空须当前用户可见）
}

struct ForkSessionReq {
    1: required string session_id (api.path="session_id")
    2: string input               (api.json="input") // 显式新输入（空=承接原会话 FinalReport 作首轮上下文）
}

struct CreateSessionView {
    1: string session_id          (api.json="session_id")
    2: string case_id             (api.json="case_id")
}

struct InjectInputReq {
    1: string session_id          (api.path="session_id")
    2: required string text       (api.json="text")
    3: optional bool takeover     (api.json="takeover")  // 接管：中断当前轮，立即以本消息开新一轮（缺省=排队续跑）
    4: list<string> file_ids      (api.json="file_ids")  // 随附附件（批次八十三；准入前绑定，下一轮消费注入）
}

struct InjectInputView {
    1: string session_id          (api.json="session_id")
    2: string status              (api.json="status")
    3: bool degraded              (api.json="degraded")  // true=取消句柄未命中，接管降级为排队续跑
}

// GetSessionEventsReq 事件面请求（SSE 与 JSON 回填共用；批B4 裸 Query 契约注记——
// format/limit/before 沿用裸 Query 形态，零 IDL 字段变更）：
//   format=json  REST 回填存量事件（缺省=SSE 流式）
//   limit        回填页大小 1~2000（缺省 500；非法 400+REQ_INVALID）
//   before       向后翻页游标（正整数事件 ID；非法 400+REQ_INVALID），与 after 互斥——
//                同传 400+PAGINATION_INVALID_COMBINATION
//   frames       帧档（批C1 裸 Query 契约注记，零 IDL 字段变更）：report=报告档
//                （仅 turn_started/report_delta/step_finished/turn_ended 四帧，
//                白名单单源 internal/engine/events/filter.go）；缺省=全量（老前端
//                零回归）；非法 400+REQ_INVALID
struct GetSessionEventsReq {
    1: string session_id          (api.path="session_id")
    2: optional i64 after         (api.query="after")  // SSE 回放游标（上次收到的事件 ID；批B4 起与裸 Query before 互斥）
}

struct CancelSessionReq {
    1: string session_id          (api.path="session_id")
}

struct CancelSessionView {
    1: string session_id          (api.json="session_id")
    2: string status              (api.json="status")
    3: bool accepted              (api.json="accepted")  // true=跨副本受理（202 异步生效，P2-1）
}

// ── 运行暂停/继续（#28，仅工作流 entry=chain；波次边界协作让行）──

struct SessionPauseView {
    1: string session_id          (api.json="session_id")
    2: string status              (api.json="status")      // paused|running
}

// ── 手动压缩（批次三十六，对标 ZCode /compact）──

struct CompactSessionReq {
    1: string session_id          (api.path="session_id")
}

struct CompactSessionView {
    1: bool compacted             (api.json="compacted")   // true=执行了折叠；false=无待折叠材料
    2: string summary             (api.json="summary")     // 折叠后摘要（compacted=true 非空）
    3: i32 pending_count          (api.json="pending_count") // 折叠后保留的近轮结论条数
}

// ── 排队输入管理面（P2-3 真队列化）──

struct QueueItemView {
    1: i64 input_id               (api.json="input_id")
    2: string text                (api.json="text")
    3: bool takeover              (api.json="takeover")
    4: string created_at          (api.json="created_at")  // RFC3339
}

struct SessionQueueView {
    1: string session_id          (api.json="session_id")
    2: list<QueueItemView> items  (api.json="items")       // admitted 条目（准入序）
}

struct QueueItemReq {
    1: string session_id          (api.path="session_id")
    2: i64 input_id               (api.path="input_id")
}

// 队列条目编辑/引导（P2-3 编辑面）：text 必填（trim 后 1..8000 字节）；
// steer=true 表示「编辑并立即执行」（同一行接管 + ErrSteered 协作中止当前轮）。
struct UpdateQueueItemReq {
    1: string session_id          (api.path="session_id")
    2: i64 input_id               (api.path="input_id")
    3: string text                (api.json="text")
    4: bool steer                 (api.json="steer")
}

struct PromoteQueueItemView {
    1: string session_id          (api.json="session_id")
    2: string status              (api.json="status")
    3: bool degraded              (api.json="degraded")    // true=取消句柄未命中，降级排队续跑
}

// ── spill 溢出存档取回面（批三百零一，控制台面与 read_spill 同会话隔离/净化/分页判据）──

struct SpillItemView {
    1: string name               (api.json="name")        // spill 定位符（裸文件名）
    2: i64 bytes                 (api.json="bytes")
    3: string created_at         (api.json="created_at")  // RFC3339（存档 mtime）
}

struct SessionSpillsView {
    1: string session_id         (api.json="session_id")
    2: list<SpillItemView> items (api.json="items")       // mtime 降序（最新在前）
}

struct SpillContentReq {
    1: string session_id         (api.path="session_id")
    2: string name               (api.query="name")       // spill 定位符（截断提示 spill: 后）
    3: optional i64 offset       (api.query="offset")     // 缺省 0 从头读
    4: optional i32 limit        (api.query="limit")      // 缺省 8192，上限 16384（与 read_spill 同）
}

struct SpillContentView {
    1: string name               (api.json="name")
    2: i64 offset                (api.json="offset")
    3: i64 bytes                 (api.json="bytes")       // 本页实取字节
    4: i64 total                 (api.json="total")       // 全文总字节
    5: bool eof                  (api.json="eof")
    6: string content            (api.json="content")
    7: optional i64 next_offset  (api.json="next_offset") // eof=false 时续页偏移
}

// ── 会话目标驻留（P3-1）──

struct SetGoalReq {
    1: string session_id          (api.path="session_id")
    2: required string objective  (api.json="objective")
}

struct SetGoalView {
    1: string session_id          (api.json="session_id")
    2: string status              (api.json="status")      // 目标状态（恒 active）
    3: i32 iteration              (api.json="iteration")   // 重设时从零计轮
}

struct CancelGoalView {
    1: string session_id          (api.json="session_id")
    2: bool cancelled             (api.json="cancelled")   // false=无 active 目标
}

// ── 会话级思考档位（P2-4）──

struct SetThinkingReq {
    1: string session_id          (api.path="session_id")
    2: required string mode       (api.json="mode")        // auto|on|off
}

struct SetThinkingView {
    1: string session_id          (api.json="session_id")
    2: string mode                (api.json="mode")
}

// ── 执行策略模式运行中切换（批次二百五十，spec 2026-10-09-dialog-zcode-alignment §1）──

struct SetPolicyModeReq {
    1: string session_id          (api.path="session_id")
    2: required string mode       (api.json="mode")        // confirm|auto|plan|full
}

struct SetPolicyModeView {
    1: string session_id          (api.json="session_id")
    2: string mode                (api.json="mode")        // 落库后回读值
}

// ── 会话级选模（批次二百五十二，spec 2026-10-09-dialog-zcode-alignment §3，全量开放拍板）──

struct SetModelReq {
    1: string session_id          (api.path="session_id")
    2: string profile             (api.json="profile")  // 档案名（/models 清单内）；空串=清除回落平台角色路由
}

struct SetModelView {
    1: string session_id          (api.json="session_id")
    2: string profile             (api.json="profile")  // 落库后回读值
}

// ── 运行中钉/解钉专家（批次二百五十五，spec dialog-zcode-alignment §5 拆批；@提及通道）──

struct SetSessionPinnedReq {
    1: string session_id          (api.path="session_id")
    2: string slug                (api.json="slug")  // 专家/链 slug；空串=解钉回落自动路由
}

struct SetSessionPinnedView {
    1: string session_id          (api.json="session_id")
    2: string pinned_expert       (api.json="pinned_expert")  // 落库后回读值
}

struct ModelOptionView {
    1: string name                (api.json="name")   // 档案名（会话 model_profile 存的就是它）
    2: string model               (api.json="model")  // 实际模型名（展示标注）
}

struct ModelsView {
    1: list<ModelOptionView> items (api.json="items")  // 已装配档案链清单（空=单档部署/未配多档案，前端隐藏选择器）
    2: bool anon_locked            (api.json="anon_locked") // 匿名强制平台缺省（选模面关闭）
}

struct ListModelsReq {
}

// GetCaseReportReq 案例报告请求（批B4 注记：裸 Query view=full|summary，空=完整档；
// 非法 400+REQ_INVALID。沿用裸 Query 形态，零 IDL 字段变更）。
struct GetCaseReportReq {
    1: string case_id             (api.path="case_id")
}

// ── 目标机预检 ──

// 主机建议项（表单下拉数据源）：来源三档 session（历史会话目标）/ memory（记忆锚点）/
// credential（SSH 凭证实例名，即 ~/.ssh/config 别名的平台侧登记）。
struct HostSuggestItem {
    1: string host                (api.json="host")
    2: string source              (api.json="source")
    3: i64 last_used              (api.json="last_used")  // 最近使用（unix 秒，0=未知）
}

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

// 集群建议 = kubeconfig 凭证实例名 + 会话 cluster 非空值去重（下拉数据源）。
struct HostSuggestView {
    1: list<HostSuggestItem> hosts     (api.json="hosts")
    2: list<string> clusters           (api.json="clusters")
}

struct RenameSessionReq {
    1: required string session_id (api.json="session_id")
    2: required string title      (api.json="title")   // ≤120 字；空=400
}

struct SessionIDReq {
    1: required string session_id (api.path="session_id")
}

struct ShareResolveReq {
    1: required string token (api.path="token") // 分享 token（路径参数）
}

struct ShareView {
    1: string token      (api.json="token")      // 分享 token（链接 = /console#/share/<token>）
    2: string session_id (api.json="session_id")
    3: string created_at (api.json="created_at") // RFC3339
}

struct ShareResolveView {
    1: string token      (api.json="token")
    2: string session_id (api.json="session_id")
    3: string share_token (api.json="share_token") // 只读分享 JWT：匿名持有者的会话读凭据（auth.enabled 下 resolve 401 缺口的闭合，2026-09-22）
}

// ── 事件载荷（批次五百一十 P1）──
// 为什么落在 session.thrift 而不是新开 idl/event.thrift：make idl-gen 只跑
// hz update --idl idl/bianque.thrift，新域文件不产生 Go 结构体；而 bianque.thrift
// 已 include session.thrift。规模超限后再拆并验证 hz 的传递 include 行为。
// 判别键是事件 type 字符串（不用 thrift enum：enum 是 int 语义，tscodegen 生成
// number，与 wire 的字符串不符）。
// 字段序 = 生产点 map 的书写序（仅供人读，JSON 与 map 序无关）。

struct EvReasoning {
    1: string agent     (api.json="agent")
    2: i32 iteration    (api.json="iteration")
    3: string text      (api.json="text")
}

struct EvText {
    1: string agent     (api.json="agent")
    2: i32 iteration    (api.json="iteration")
    3: string text      (api.json="text")
}

// reasoning_delta 与 text_delta 共用本形态（同一个发布点按 kind 分派）。
struct EvTextDelta {
    1: string agent     (api.json="agent")
    2: i32 iteration    (api.json="iteration")
    3: i32 seq          (api.json="seq")   // 分片序号：(kind,round) 内单调
    4: string text      (api.json="text")  // 分片而非快照
}

struct EvToolCall {
    1: string agent     (api.json="agent")
    2: i32 iteration    (api.json="iteration")
    3: string tool      (api.json="tool")
    4: string call_id   (api.json="call_id") // 配对键（无上游 call_id 时由 digest 派生）
    5: string args      (api.json="args")    // 已按 contract.CapToolArgs 截断
}

struct EvToolResult {
    1: string agent                      (api.json="agent")
    2: string tool                       (api.json="tool")
    3: string result                     (api.json="result")   // 已脱 MCP 信封 + 截断
    4: optional bool spill_truncated      (api.json="spill_truncated")
    5: optional string spill             (api.json="spill")
    6: optional string call_id           (api.json="call_id")
    7: optional i64 latency_ms           (api.json="latency_ms")
    8: optional string identity_verdict  (api.json="identity_verdict")
    9: list<EvChartSpec> charts          (api.json="charts") // 本次调用合成图表（刀2；恒非 null，空=[]——非 optional：生产者须恒出键）
}

// 图表规格镜像（与内核 protocol.ChartSpec 字段与 json 标签零漂移——events 契约
// 测试做构造器↔IDL 往返判等；空 omitempty 键不产出）。
struct EvChartItem {
    1: string label  (api.json="label")
    2: double value  (api.json="value")
}
struct EvChartPoint {
    1: optional string t  (api.json="t")
    2: double v           (api.json="v")
}
struct EvChartSeries {
    1: string label                        (api.json="label")
    2: optional list<EvChartPoint> points  (api.json="points")
}
struct EvChartNode {
    1: string id              (api.json="id")
    2: string label           (api.json="label")
    3: optional string status (api.json="status") // ok|warn|down|空
    4: optional string group  (api.json="group")
}
struct EvChartEdge {
    1: string from            (api.json="from")
    2: string to              (api.json="to")
    3: optional string label  (api.json="label")
    4: optional string status (api.json="status")
}
struct EvChartEvent {
    1: optional string time   (api.json="time")
    2: string label           (api.json="label")
    3: optional string status (api.json="status")
    4: optional string desc   (api.json="desc")
}
struct EvChartSpec {
    1: string type                        (api.json="type") // pie|line|bar|topo|timeline
    2: optional string title              (api.json="title")
    3: optional string unit               (api.json="unit")
    4: optional list<EvChartItem> items    (api.json="items")
    5: optional list<EvChartSeries> series (api.json="series")
    6: optional list<EvChartNode> nodes    (api.json="nodes")
    7: optional list<EvChartEdge> edges    (api.json="edges")
    8: optional list<EvChartEvent> events  (api.json="events")
}

struct EvStepFinished {
    1: string agent     (api.json="agent")
    2: string status    (api.json="status")
}

// ── 节点级重跑（M3-C3，kernel#561 Reopen/ForceRun 的计划面出口）──
//
// 仅终态会话：reopen=目标+内核依赖闭包级联后继（Reopened 显形）；force=仅目标、
// 其余复用节点产物。执行面（种子续跑/重开会话/同输入再跑）在服务层原子完成，
// 本响应回显计划（run/skip/reopened）供前端展示「将重跑哪些节点」。
struct RerunNodeReq {
    1: string session_id (api.path="session_id")
    2: string node_id    (api.json="node_id")                  // 目标节点 ID（图内）
    3: string mode       (api.json="mode")                     // reopen|force
}

struct RerunNodeView {
    1: string session_id  (api.json="session_id")
    2: string chain_slug  (api.json="chain_slug")
    3: string node_id     (api.json="node_id")
    4: string mode        (api.json="mode")
    5: list<string> run      (api.json="run")                  // 本次执行节点（含目标）
    6: list<string> skip     (api.json="skip")                 // 复用产物的已完成节点
    7: list<string> reopened (api.json="reopened")             // 被作废完成记录的节点（force 恒空）
    8: list<string> anomalies (api.json="anomalies")           // 内核不一致报告（扁平串，不吞）
}

// ── 运行详情节点检查器（LoopForge 对标第二波）──
//
// 数据面 = bq_chain_node_result（节点产物持久表，节点级重跑的地基）。清单端点只出
// 元数据（大报告不进列表）；详情端点才回 report 原始 JSON（protocol.Report 线格式，
// 前端按结论/证据/影响分栏渲染）。事件型节点（condition/approval/notify 等不产
// 报告）不在本清单内——前端节点表仍以 chain_node 事件流为准，本端点负责补「产物」。
struct SessionNodeView {
    1: string node_id      (api.json="node_id")
    2: string chain_slug   (api.json="chain_slug")
    3: string ref          (api.json="ref")          // 续跑凭据（专家 slug / 工具引用）
    4: string status       (api.json="status")
    5: string updated_at   (api.json="updated_at")   // RFC3339
    6: optional string report (api.json="report")    // protocol.Report JSON（仅详情端点）
    7: i64 event_id_start  (api.json="event_id_start") // 执行窗口起始事件 ID（0=历史产物/未捕获）
    8: i64 event_id_end    (api.json="event_id_end")   // 执行窗口结束事件 ID
    9: bool stale          (api.json="stale")          // 旧结果（节点被重开待重跑；新结果落库自动清除）
}

struct SessionNodesView {
    1: string session_id          (api.json="session_id")
    2: list<SessionNodeView> nodes (api.json="nodes")
}

struct SessionNodeReq {
    1: string session_id (api.path="session_id")
    2: string node_id    (api.path="node_id")
}


// 历史运行回放（#19）：以当前配置重跑源会话首条输入，产出成对样本。
struct ReplaySessionReq {
    1: string session_id (api.path="session_id")
    2: optional string input (api.json="input")   // 空=源会话首条 user_input
}

struct ReplaySessionView {
    1: string session_id        (api.json="session_id")
    2: string case_id           (api.json="case_id")
    3: string source_session_id (api.json="source_session_id")
}
