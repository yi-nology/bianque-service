// approval.thrift — 审批域契约：审批单视图/决策（L4 双确认）（拆分自 bianque.thrift；包名=文件名，见 bianque.thrift 头注）。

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
    14: string created_at         (api.json="created_at")           // RFC3339（审批中心列表列）
    15: string approved_steps     (api.json="approved_steps")       // 批736：部分放行步骤集 JSON 串（空=全量放行）
    16: optional string delegated_to (api.json="delegated_to")      // 批C3：pending 单当前被委派决策人（bq_event approval_delegated 帧投影，零 DDL；未委派为空）
}

struct DecideReq {
    1: string approval_id         (api.path="approval_id")
    2: required string decision   (api.json="decision")
    4: string note                (api.json="note")
    5: string confirm_phrase      (api.json="confirm_phrase")
    6: string scope               (api.json="scope")  // 批次五十一：approved 时可授 session_same（本会话同类不再确认）；L4 拒绝授予
    7: optional list<i64> approved_steps (api.json="approved_steps")  // 批736：部分放行步骤集（1-based 与 plan steps 对齐）；空/缺省=全量放行
    8: optional string delegate_to (api.json="delegate_to")  // 批C3：decision="delegate" 时的受委派人（校验链见 ApprovalSvc.Delegate：非空/≠委派人/单 pending/非 L4/目标持 PermApprovalDecide 且未停用）
    9: optional bool execute (api.json="execute")  // 批F1：仅 request_type=plan 的 pending 单受理——
                                                   // true=批准并执行（引擎走 ExecuteAndVerify）；
                                                   // false/缺省=仅认可方案（现状 FinalizePlanOnly）；
                                                   // 非 plan 单传 true → 400 + REQ_INVALID
    10: optional string target_node (api.json="target_node") // #26：decision="rework" 时必填——
                                                   // 退回重跑的目标节点（须在链图内）；驳回当前
                                                   // 闸门并以该节点为起点续跑（复用上游产物）
}

// ── 审批节点级退回重跑（#26，仅 chain_gate）──

struct ChainNodeTargetView {
    1: string node_id             (api.json="node_id")
    2: string status              (api.json="status")   // 最近一次 chain_node 事件状态
}

struct ChainNodeTargetsView {
    1: string session_id          (api.json="session_id")
    2: list<ChainNodeTargetView> nodes (api.json="nodes")
}

struct DecideView {
    1: string status              (api.json="status")
    2: optional string delegated_to (api.json="delegated_to")  // 批C3：decision="delegate" 时回显受委派人（status 恒 pending）；常规决策为空
}

struct GetApprovalReq {
    1: string approval_id         (api.path="approval_id")
}

struct ListApprovalsReq {
    1: string status (api.query="status")  // pending|approved|rejected|expired|cancelled；空=全部
    2: i32 limit     (api.query="limit")   // 宽容钳制口径：缺省/≤0 回落 50；>200 钳到 200（数值越界一律 200 不拒绝）；仅类型非法（非整数值）绑定校验 400（契约测试勿按"数值越界 4xx"产用例，huginn 报告 2026-09-19 O1）
    3: i32 offset    (api.query="offset")
}

struct ApprovalListView {
    1: list<ApprovalView> items (api.json="items")
    2: i64 total                (api.json="total")  // 当前 status 过滤下的总数（分页判据）
}
