// overview.thrift — 平台总览域契约（控制台仪表盘，对标 OpenOcta overview；数据全部现表聚合，无新表）
// （拆分自 bianque.thrift；包名=文件名，见 bianque.thrift 头注）。

include "audit.thrift"

struct TrendPointView {
    1: string date     (api.json="date")     // 本地时区 MM-DD
    2: i64 sessions    (api.json="sessions")
    3: i64 tokens      (api.json="tokens")   // prompt+completion 合计
    4: double cost_usd (api.json="cost_usd")
}

struct OverviewSessionsView {
    1: i64 total            (api.json="total")
    2: i64 active           (api.json="active")            // created+running（活跃中）
    3: i64 waiting_approval (api.json="waiting_approval")
    4: i64 succeeded        (api.json="succeeded")
    5: i64 failed           (api.json="failed")
    6: i64 cancelled        (api.json="cancelled")
    7: i64 today            (api.json="today")             // 本地时区自然日
}

struct OverviewUsageView {
    1: i64 prompt_tokens     (api.json="prompt_tokens")
    2: i64 completion_tokens (api.json="completion_tokens")
    3: i64 llm_calls         (api.json="llm_calls")
    4: double cost_usd       (api.json="cost_usd")
    5: i64 sessions_7d       (api.json="sessions_7d")
    6: string since          (api.json="since")  // 7 日窗口起点 RFC3339
}

struct OverviewAssetsView {
    1: i64 experts_enabled    (api.json="experts_enabled")
    2: i64 experts_total      (api.json="experts_total")
    3: i64 skills             (api.json="skills")
    4: i64 mcp_enabled        (api.json="mcp_enabled")
    5: i64 mcp_total          (api.json="mcp_total")
    6: i64 credentials        (api.json="credentials")
    7: i64 automations_active (api.json="automations_active")
    // degraded 聚合失败降级的面（该面计 0，页面不 500）——单面故障不拖垮总览
    8: list<string> degraded  (api.json="degraded")
}

struct KeyCountView {
    1: string key (api.json="key")
    2: i64 n      (api.json="n")
}

struct OverviewLlmView {
    1: bool mock    (api.json="mock")   // true=占位链（未配 key/显式 BQ_LLM_MOCK）——mock 诚实化状态面
    2: string model (api.json="model")  // 实际缺省链模型名（mock 模式=mock-model）
}

// OverviewSessionsExtView 会话可靠性扩展（批次一百五十八，顶层平行键 sessions_ext 直出；
// 批一百六十五回填 IDL——handler 仍走本地结构 overviewSessionsExtResp，Go regen 挂账）。
struct OverviewSessionsExtView {
    1: i64 completed         (api.json="completed")          // 窗口内终态（succeeded+failed）
    2: double success_rate      (api.json="success_rate")       // 窗口成功率 0-100
    3: double success_rate_prev (api.json="success_rate_prev")  // 上一同长窗口（同环比）
}

// OverviewUsageExtView 用量同环比/诊断负荷扩展（批次一百五十八，顶层平行键 usage_ext）。
struct OverviewUsageExtView {
    1: i64 sessions_prev   (api.json="sessions_prev")
    2: i64 tokens_prev     (api.json="tokens_prev")     // prompt+completion 合计
    3: i64 llm_calls_prev  (api.json="llm_calls_prev")
    4: double cost_usd_prev   (api.json="cost_usd_prev")
    5: i64 duration_min    (api.json="duration_min")    // 窗口内终态会话时长合计（分钟）
}

// OverviewLatencyView LLM 时延分位（llm_usage payload duration_ms 样本，近偏置取最近 2 万条）。
struct OverviewLatencyView {
    1: i64 p50_ms  (api.json="p50_ms")
    2: i64 p95_ms  (api.json="p95_ms")
    3: i64 samples (api.json="samples")
}

// OverviewQualityView 合议质量（verdict_judged 事件聚合）。
struct OverviewQualityView {
    1: i64 total           (api.json="total")            // 合议总次数（含跳过态）
    2: i64 skipped         (api.json="skipped")          // judge_error 等跳过态次数
    3: i64 conflicts       (api.json="conflicts")        // 含 dispute/reject 立场的合议次数
    4: double conflict_rate   (api.json="conflict_rate")   // 0-100
    5: i64 high_confidence (api.json="high_confidence")  // confidence=high 次数
}

// OverviewFollowupView 跟进率（批次一百八十九 R5 第一步）：窗口内成功会话中终报携带
// followups 的占比——「本轮结论未闭环」端到端信号，链级条件回边（R5 二步）拍板数据源。
struct OverviewFollowupView {
    1: i64 total         (api.json="total")          // 窗口内成功会话数
    2: i64 with_followup (api.json="with_followup")  // 终报携带 followups 的会话数
    3: double rate       (api.json="rate")           // 0-100
}

// OverviewRouteSourceView 命中层分布行（intent_routed payload.source；批次二百四十一）。
struct OverviewRouteSourceView {
    1: string source (api.json="source")  // keyword|keyword-hard|disambig|fallback|llm|semantic…
    2: i64 n         (api.json="n")
}

// OverviewRouteStatsView 路由轨道观察（批次二百四十一，批 196 R3 track 落点侧口径的看板
// 数据源）：intent_routed 事件按轨道分布 + 误路由纠偏信号（clarify 反问挂起/
// arbitrated 词面仲裁翻案/fallback 词面兜底落点）。误路由无 ground truth——本卡显形
// 纠偏面原料，非结论数字。
struct OverviewRouteStatsView {
    1: i64 total         (api.json="total")
    2: i64 general       (api.json="general")        // 通用轨落点（generalist/self/websearch/空）
    3: i64 deterministic (api.json="deterministic")  // 确定性轨落点
    4: double general_rate (api.json="general_rate") // 0-100
    5: i64 clarify       (api.json="clarify")        // 反问挂起
    6: i64 arbitrated    (api.json="arbitrated")     // 仲裁翻案
    7: i64 fallback      (api.json="fallback")       // 词面兜底
    8: i64 no_track      (api.json="no_track")       // 轨道缺失（批一百九十六部署前存量）
    9: list<OverviewRouteSourceView> sources (api.json="sources") // 命中层分布（降序 TOP6）
}

// OverviewFailureBucketView 失败归因分桶行（session_finished error 载荷关键词启发式）。
struct OverviewFailureBucketView {
    1: string key (api.json="key")  // budget|timeout|rate_limit|auth|tool_mcp|network|llm|other
    2: i64 n      (api.json="n")
}

// OverviewFailureDailyView 逐日失败数（失败曲线；与趋势同日期轴）。
struct OverviewFailureDailyView {
    1: string date   (api.json="date")
    2: i64 failed (api.json="failed")
}

// OverviewFailuresView 失败归因卡聚合（UI 明示启发式口径）。
struct OverviewFailuresView {
    1: i64 total                          (api.json="total")
    2: list<OverviewFailureBucketView> buckets (api.json="buckets")
    3: list<OverviewFailureDailyView> daily    (api.json="daily")
}

// OverviewAlertItemView 告警行最小投影（行点击直达关联会话）。
struct OverviewAlertItemView {
    1: string severity   (api.json="severity")    // critical|warning|info
    2: string host       (api.json="host")
    3: string title      (api.json="title")
    4: string status     (api.json="status")      // received|creating|session_created|merged|correlated
    5: string session_id (api.json="session_id")
    6: string starts_at  (api.json="starts_at")
    7: string created_at (api.json="created_at")  // RFC3339
}

// OverviewAlertsView 告警汇总卡（平台面，仅 admin 视角聚合）。
struct OverviewAlertsView {
    1: i64 total    (api.json="total")
    2: i64 critical (api.json="critical")
    3: i64 warning  (api.json="warning")
    4: i64 info     (api.json="info")
    5: list<OverviewAlertItemView> recent (api.json="recent")
}

struct OverviewView {
    1: OverviewSessionsView sessions    (api.json="sessions")
    2: OverviewUsageView usage          (api.json="usage")
    3: list<TrendPointView> trend       (api.json="trend")          // 近 7 天逐日（含空日补零）
    4: OverviewAssetsView assets        (api.json="assets")
    5: i64 approvals_pending            (api.json="approvals_pending")
    6: list<audit.AuditItemView> recent_audit (api.json="recent_audit")   // 最近 8 条
    7: list<KeyCountView> agent_dist    (api.json="agent_dist")           // 近 7 天专家环节调用 TOP8（柱状图）
    8: OverviewLlmView llm              (api.json="llm")
    // ── 洞察面扩展（批次一百五十八 handler 直出，批一百六十五回填 IDL；缺省=旧服务端/
    // 取数失败，对应卡隐藏）──
    9:  optional i32 window_days             (api.json="window_days")  // 回显聚合窗口档位（批B4：days query 7|14|30，缺省 7，非法 400+REQ_INVALID）
    10: optional OverviewSessionsExtView sessions_ext (api.json="sessions_ext") // 可靠性+成功率同环比
    11: optional OverviewUsageExtView usage_ext       (api.json="usage_ext")    // 同环比+诊断负荷
    12: optional OverviewLatencyView latency   (api.json="latency")     // nil=取数失败卡隐藏
    13: optional OverviewQualityView quality   (api.json="quality")     // 非 admin 为本人会话口径
    14: optional OverviewFailuresView failures (api.json="failures")
    15: optional OverviewAlertsView alerts     (api.json="alerts")      // 仅 admin 视角下发
    16: optional OverviewFollowupView followups (api.json="followups")   // 跟进率（批次一百八十九 R5 回边拍板数据源）
    17: optional OverviewBrainExtView brain     (api.json="brain")       // 仅 admin：24h 全局事件类型直方图（批次二百二十三「科室脑区」卡；脑区映射在前端）
    18: optional OverviewRouteStatsView route   (api.json="route")       // 路由轨道观察（批次二百四十一 R3 看板；nil=取数失败卡隐藏；handler 本地结构直出，同 followups 先例）
}

// ── 用量/成本报表（批次八十七；admin 视角）──

struct UsageDailyRowView {
    1: string date                 (api.json="date")
    2: i32 sessions                (api.json="sessions")
    3: i64 prompt_tokens           (api.json="prompt_tokens")
    4: i64 completion_tokens       (api.json="completion_tokens")
    5: double cost_usd             (api.json="cost_usd")
    6: i32 failed                  (api.json="failed")        // 逐日失败数（批次一百五十八）
    7: i64 duration_min            (api.json="duration_min")  // 终态会话时长合计分钟（诊断负荷）
}

struct UsageCreatorRowView {
    1: string creator              (api.json="creator")
    2: i32 sessions                (api.json="sessions")
    3: i64 prompt_tokens           (api.json="prompt_tokens")
    4: i64 completion_tokens       (api.json="completion_tokens")
    5: double cost_usd             (api.json="cost_usd")
}

// UsageTeamRowView 按团队聚合行（挂团会话；个人会话不进此维度，批次一百五十八）。
struct UsageTeamRowView {
    1: string team                 (api.json="team")  // 团队名（无名字回落 slug）
    2: i32 sessions                (api.json="sessions")
    3: i64 prompt_tokens           (api.json="prompt_tokens")
    4: i64 completion_tokens       (api.json="completion_tokens")
    5: double cost_usd             (api.json="cost_usd")
}

struct UsageModelRowView {
    1: string model                (api.json="model")
    2: i32 calls                   (api.json="calls")
    3: i64 prompt_tokens           (api.json="prompt_tokens")
    4: i64 completion_tokens       (api.json="completion_tokens")
    5: i64 avg_ms                  (api.json="avg_ms")    // 平均调用耗时（duration_ms 均值，批次一百五十八）
    6: double cost_usd             (api.json="cost_usd")  // 批次一百五十八
    7: i64 unpriced_calls          (api.json="unpriced_calls") // M5-A：未配价调用数（≠免费模型）
}

struct UsageReportView {
    1: i32 days                    (api.json="days")
    2: string generated_at         (api.json="generated_at")
    3: list<UsageDailyRowView> daily      (api.json="daily")
    4: list<UsageCreatorRowView> by_creator (api.json="by_creator")
    5: list<UsageModelRowView> by_model     (api.json="by_model")
    6: list<UsageTeamRowView> by_team       (api.json="by_team")  // 批次一百五十八团队段
    7: i64 unpriced_calls                   (api.json="unpriced_calls") // M5-A：窗口未配价调用总数
}

struct GetUsageReportReq {
    1: optional i32 days           (api.query="days")   // 缺省 7，钳 1~90
    2: optional string team_slug   (api.query="team_slug") // 团队切片（批次二百四十四：admin 任意/空=全量；非 admin 须本队团队长）
}

// OverviewBrainExtView 全局事件类型直方图（批次二百二十三）：type→count 原始计数，
// 脑区映射单源在前端 utils/brain.ts——后端不做解剖语义。取数失败/非 admin 键缺省（卡隐藏）。
struct OverviewBrainExtView {
    1: i32 window_hours              (api.json="window_hours")
    2: map<string, i64> counts       (api.json="counts")
}

// ActivityItemView 总览实时活动流（SSE）的**单帧数据形态**。
//
// # 为什么它在这里
//
// 活动流的帧原先**在契约里没有任何声明面**：IDL 上该端点声明的是
// overview.OverviewView（一个**与实际帧毫无关系**的占位类型），而前端
// 自己在 web/src/hooks/useOverviewActivity.ts 里**手写**了一份 wire 类型。
// 于是同一份帧形态散在两处、互不校验：生产者（repo.ActivityRow）改字段，
// 前端那份手写类型不跟着改 → 控制台的活动流静默少字段/显空值。
//
// 本结构是帧形态的**声明面**：前端类型由 IDL 生成（不再手编），
// 字段集与生产者的对齐由 biz/handler/bianque/activity_wire_test.go 钉住。
// 改任一侧 → 那条用例变红。
struct ActivityItemView {
    1: i64 id            (api.json="id")          // 事件 id（= SSE id 游标）
    2: string session_id (api.json="session_id")
    3: string type       (api.json="type")        // repo.ActivityTypes 族（生命周期/告警/审批/…）
    4: string level      (api.json="level")       // info / warn / error
    5: string title      (api.json="title")       // 会话标题
    6: string creator    (api.json="creator")     // 属主（非 admin 只收自己会话的事件）
    7: string created_at (api.json="created_at")  // RFC3339
}

// ── 效能报表（M5-B1，spec §7.2）──
//
// 口径：success_rate 分母=已结算（succeeded+failed；cancelled 独立计数不入分母）；
// 耗时只采终态顶层 run；manual_decisions 排除 system_policy 代批。
struct EfficiencyBucketView {
    1: string bucket            (api.json="bucket")   // day=YYYY-MM-DD / week=YYYY-Www / month=YYYY-MM
    2: i64 sessions             (api.json="sessions")
    3: i64 succeeded            (api.json="succeeded")
    4: i64 failed               (api.json="failed")
    5: i64 cancelled            (api.json="cancelled")
    6: double success_rate      (api.json="success_rate") // 0-100（仅已结算分母）
    7: i64 tokens               (api.json="tokens")
    8: double cost_usd          (api.json="cost_usd")
    9: i64 manual_decisions     (api.json="manual_decisions")
    10: i64 avg_duration_min    (api.json="avg_duration_min")
}

// 档位计数（M5 收口 issue #5「档位使用分布」）：value 原值，空串归一为 default。
struct ModeCountView {
    1: string value     (api.json="value")
    2: i64 sessions     (api.json="sessions")
}

struct EfficiencyReportView {
    1: i32 days                          (api.json="days")
    2: string bucket_unit                (api.json="bucket_unit") // day|week|month
    3: string generated_at               (api.json="generated_at")
    4: list<EfficiencyBucketView> buckets (api.json="buckets")
    5: EfficiencyBucketView totals       (api.json="totals")
    // 三套正交档位分布（窗口全量；计数降序）。只回答「用了多少」，不作收敛依据。
    6: optional list<ModeCountView> conv_modes    (api.json="conv_modes")
    7: optional list<ModeCountView> policy_modes  (api.json="policy_modes")
    8: optional list<ModeCountView> thinking_modes (api.json="thinking_modes")
}

struct GetEfficiencyReportReq {
    1: optional i32 days      (api.query="days")    // 缺省 30，钳 7..365
    2: optional string bucket (api.query="bucket")  // day（缺省）|week|month
}

