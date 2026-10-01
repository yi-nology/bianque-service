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

struct OverviewView {
    1: OverviewSessionsView sessions    (api.json="sessions")
    2: OverviewUsageView usage          (api.json="usage")
    3: list<TrendPointView> trend       (api.json="trend")          // 近 7 天逐日（含空日补零）
    4: OverviewAssetsView assets        (api.json="assets")
    5: i64 approvals_pending            (api.json="approvals_pending")
    6: list<audit.AuditItemView> recent_audit (api.json="recent_audit")   // 最近 8 条
    7: list<KeyCountView> agent_dist    (api.json="agent_dist")           // 近 7 天专家环节调用 TOP8（柱状图）
    8: OverviewLlmView llm              (api.json="llm")
}

// ── 用量/成本报表（批次八十七；admin 视角）──

struct UsageDailyRowView {
    1: string date                 (api.json="date")
    2: i32 sessions                (api.json="sessions")
    3: i64 prompt_tokens           (api.json="prompt_tokens")
    4: i64 completion_tokens       (api.json="completion_tokens")
    5: double cost_usd             (api.json="cost_usd")
}

struct UsageCreatorRowView {
    1: string creator              (api.json="creator")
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
}

struct UsageReportView {
    1: i32 days                    (api.json="days")
    2: string generated_at         (api.json="generated_at")
    3: list<UsageDailyRowView> daily      (api.json="daily")
    4: list<UsageCreatorRowView> by_creator (api.json="by_creator")
    5: list<UsageModelRowView> by_model     (api.json="by_model")
}

struct GetUsageReportReq {
    1: optional i32 days           (api.query="days")   // 缺省 7，钳 1~90
}
