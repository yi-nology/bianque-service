// settings.thrift — 设置域契约：控制台设置页（LLM 服务配置读/写/探测，spec
// 2026-09-20-console-settings-page）。文件配置为基座，写路径落 DB 覆盖层并热换装。

// ── 多模型档案 + 角色分配（fast 切片 / deep 深度思考 / judge 裁决）──

struct LLMProfileView {
    1: string name                (api.json="name")                // 档案名=ID（不可改名）
    2: string base_url            (api.json="base_url")            // OpenAI 兼容端点
    3: string api_key_env         (api.json="api_key_env")         // Key 环境变量名（优先通道；已设置时提交新明文密钥会被写面拒绝）
    4: string model               (api.json="model")               // 该档模型名
    5: string fallback_model      (api.json="fallback_model")      // 同端点备档（空=不启用 failover）
    6: i32 timeout_seconds        (api.json="timeout_seconds")     // 单次请求超时（0=默认）
    7: i32 context_tokens         (api.json="context_tokens")      // 上下文窗口（0=默认）
    8: i32 max_output_tokens      (api.json="max_output_tokens")   // 输出上限（0=派生）
    9: bool api_key_set           (api.json="api_key_set")         // env 或密封值任一存在
    10: string api_key_masked     (api.json="api_key_masked")      // 掩码展示（尾 4 位）
    11: bool api_key_env_set      (api.json="api_key_env_set")     // 环境变量名非空且当前已设置（遮蔽态判据，批次三百二十二）
    12: string api_key_source     (api.json="api_key_source")      // 生效密钥来源：env|sealed|none（显性化遮蔽态）
}

struct LLMRolesView {
    1: string fast                (api.json="fast")                // 切片/快链：意图分诊/日常问答/聚合
    2: string deep                (api.json="deep")                // 深度思考：方案生成/安全审计等强链
    3: string judge               (api.json="judge")               // 结论合议裁决（workflow/verdict-judge）
}

struct LLMSettingsView {
    1: list<LLMProfileView> profiles (api.json="profiles")
    2: LLMRolesView roles            (api.json="roles")
    3: bool mock                     (api.json="mock")             // 当前模型链是否 mock 桩
    4: bool overridden               (api.json="overridden")       // 存在档案存档
    5: map<string, PricingEntry> pricing (api.json="pricing")      // 生效定价=文件基座⊕覆盖
}

struct LLMProfileReq {
    1: string name                (api.json="name")
    2: string base_url            (api.json="base_url")
    3: string api_key_env         (api.json="api_key_env")
    4: string model               (api.json="model")
    5: string fallback_model      (api.json="fallback_model")
    6: i32 timeout_seconds        (api.json="timeout_seconds")
    7: i32 context_tokens         (api.json="context_tokens")
    8: i32 max_output_tokens      (api.json="max_output_tokens")
    9: string api_key             (api.json="api_key")             // 写-only；空=保持该档案现有密封值；api_key_env 已设置时提交新明文=拒绝（env 遮蔽，批次三百二十二）
    10: bool revoke_key           (api.json="revoke_key")          // 吊销该档案密封密钥（删密封行；env 通道仍在）
}

struct PricingEntry {
    1: double input_per_m         (api.json="input_per_m")         // USD / 1M input tokens
    2: double output_per_m        (api.json="output_per_m")        // USD / 1M output tokens
}

struct UpdateLLMSettingsReq {
    // 全量语义：不在列表中的既有档案=删除（连同其密封密钥）。
    1: list<LLMProfileReq> profiles (api.json="profiles")
    2: LLMRolesView roles           (api.json="roles")
    3: map<string, PricingEntry> pricing (api.json="pricing")  // 定价覆盖全量（提交即落库+热更）
    4: bool pricing_set             (api.json="pricing_set")  // false=本次不动定价
}

struct UpdateLLMSettingsView {
    1: LLMSettingsView settings   (api.json="settings")            // 保存后的生效视图
}

struct TestLLMReq {
    // 未提供（空串/0）的字段回落当前生效值；探测直打目标端点，不经 mock 桩。
    1: string base_url            (api.json="base_url")
    2: string model               (api.json="model")
    3: string api_key             (api.json="api_key")
    4: i32 timeout_seconds        (api.json="timeout_seconds")
}

struct TestLLMView {
    1: bool ok                    (api.json="ok")
    2: i64 latency_ms             (api.json="latency_ms")
    3: string reply               (api.json="reply")               // 模型回复摘录（ok=true）
    4: string error               (api.json="error")               // 失败原因（ok=false）
    5: string key_source          (api.json="key_source")          // 本次探测所用密钥来源：submitted|env|sealed|none（批次三百二十二，测的是哪把钥匙）
}

// ── 治理与通知组（审批治理 / 诊断链与合议 / IM 推送；保存即经各 setter 热生效）──

struct GovernanceSettingsView {
    // 审批治理
    1: i32 approval_timeout_minutes   (api.json="approval_timeout_minutes")   // 审批默认超时（超时 deny by default；写面 [1,1440] 分钟；文件基座可秒级如 30s）
    2: bool require_separate_approver (api.json="require_separate_approver")  // 审批人≠提审人
    3: bool fast_track_enabled        (api.json="fast_track_enabled")         // 快速通道（低风险短超时档）
    4: i32 fast_track_timeout_minutes (api.json="fast_track_timeout_minutes") // 写面 [1,1440] 分钟；缺省 5 分钟只属于文件基座
    5: i32 fast_track_max_risk        (api.json="fast_track_max_risk")        // 走快速档的最高风险等级（1=仅 LOW；写面 [1,4]）
    // 诊断链与合议
    6: bool chain_allow_execute       (api.json="chain_allow_execute")        // 链内 execute 节点总闸（生产缺省关）
    7: bool judge_enabled             (api.json="judge_enabled")              // 结论合议总开关
    // 通知推送
    8: string notify_url              (api.json="notify_url")                 // 群机器人 webhook（空=不推送）
    9: string notify_channel          (api.json="notify_channel")             // wecom|dingtalk|feishu|raw（显式空串非法——「缺省 wecom」只属于文件基座）
    10: string notify_base_url        (api.json="notify_base_url")            // 控制台外网前缀（决策回链）
    11: bool session_reports          (api.json="session_reports")            // 手工会话终态报告卡推送
    12: bool overridden               (api.json="overridden")                 // 存在 DB 覆盖层
    13: i32 session_timeout_minutes   (api.json="session_timeout_minutes")    // 编排墙钟上限（0=关闭）
    14: i32 step_timeout_seconds      (api.json="step_timeout_seconds")       // 单环节 LLM 上限（0=不限）
    // 语义路由与公开检索（批次二百；embedding 端点本身=rag.embedding conf 段，改端点须重启）
    15: bool semantic_enabled         (api.json="semantic_enabled")           // 语义路由层总闸（embedding 未配置时实际旁路）
    16: double semantic_min_score     (api.json="semantic_min_score")         // cosine 命中下限 [0,1)；显式 0=全命中（关闭过滤）——「0=缺省 0.5」仅指文件基座未配
    17: string websearch_base_url     (api.json="websearch_base_url")         // SearXNG 实例地址（空=关闭概念类调研）
    18: i32 websearch_top_k           (api.json="websearch_top_k")            // 检索条数（写面 [1,20]；「缺省 5」仅指文件基座未配）
    19: optional list<string> overridden_fields (api.json="overridden_fields") // 被 DB 覆盖层钉住的字段名（json 键名）；空=全部回落文件基座
}

struct UpdateGovernanceSettingsReq {
    // 三态语义：optional 缺席=回落文件基座该字段；显式 0 / 空串 = 该值本身（0 不再兼任「回落」信号）。
    1: optional i32 approval_timeout_minutes   (api.json="approval_timeout_minutes")
    2: optional bool require_separate_approver (api.json="require_separate_approver")
    3: optional bool fast_track_enabled        (api.json="fast_track_enabled")
    4: optional i32 fast_track_timeout_minutes (api.json="fast_track_timeout_minutes")
    5: optional i32 fast_track_max_risk        (api.json="fast_track_max_risk")
    6: optional bool chain_allow_execute       (api.json="chain_allow_execute")
    7: optional bool judge_enabled             (api.json="judge_enabled")
    8: optional string notify_url              (api.json="notify_url")
    9: optional string notify_channel          (api.json="notify_channel")
    10: optional string notify_base_url        (api.json="notify_base_url")
    11: optional bool session_reports          (api.json="session_reports")
    12: optional i32 session_timeout_minutes   (api.json="session_timeout_minutes")
    13: optional i32 step_timeout_seconds      (api.json="step_timeout_seconds")
    14: optional bool semantic_enabled         (api.json="semantic_enabled")
    15: optional double semantic_min_score     (api.json="semantic_min_score")
    16: optional string websearch_base_url     (api.json="websearch_base_url")
    17: optional i32 websearch_top_k           (api.json="websearch_top_k")
}

struct UpdateGovernanceSettingsView {
    1: GovernanceSettingsView settings (api.json="settings")
}

// ── 角色模型策略（批次八十七）：role→允许档案集（空=不限）；换装守门 ──

struct ModelPolicySetView {
    1: list<string> fast   (api.json="fast")
    2: list<string> deep   (api.json="deep")
    3: list<string> judge  (api.json="judge")
}

struct GetModelPoliciesView {
    1: ModelPolicySetView policies (api.json="policies")
}

struct UpdateModelPoliciesReq {
    1: required ModelPolicySetView policies (api.json="policies")
}

struct UpdateModelPoliciesView {
    1: ModelPolicySetView policies (api.json="policies")
}
