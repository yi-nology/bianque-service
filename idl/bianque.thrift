// bianque.thrift — API 契约唯一事实源
// 变更流程：改本文件 → `hz update -idl idl/bianque.thrift` → git diff 即评审材料
// 例外（custom 注册）：GET /sessions/:id/events（SSE 流式）、
// GET /cases/:id/report（Markdown 直出）——路由声明在此，handler 体手写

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
}

struct StepView {
    1: i64 id                     (api.json="id")
    2: string agent_slug          (api.json="agent_slug")
    3: string step_type           (api.json="step_type")
    4: string status              (api.json="status")
    5: string error               (api.json="error")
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
}

// ── 审批 ──

struct ApprovalView {
    1: string approval_id         (api.json="approval_id")
    2: string case_id             (api.json="case_id")
    3: string status              (api.json="status")
    4: string request_type        (api.json="request_type")
    5: i64 risk_level             (api.json="risk_level")
    6: string decision_note       (api.json="decision_note")
}

struct DecideReq {
    1: string approval_id         (api.path="approval_id")
    2: required string decision   (api.json="decision")
    3: string operator            (api.json="operator")
    4: string note                (api.json="note")
    5: string confirm_phrase      (api.json="confirm_phrase")
}

struct DecideView {
    1: string status              (api.json="status")
}

struct GetApprovalReq {
    1: string approval_id         (api.path="approval_id")
}

struct GetCaseReportReq {
    1: string case_id             (api.path="case_id")
}

struct EmptyResp {}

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

    // 审批单详情
    ApprovalView GetApproval(1: GetApprovalReq req) (api.get="/api/v1/approvals/:approval_id")

    // 审批决策（L4 需 confirm_phrase 两次）
    DecideView Decide(1: DecideReq req) (api.post="/api/v1/approvals/:approval_id/decide")

    // 案例报告（Markdown 直出——custom handler 体）
    string GetCaseReport(1: GetCaseReportReq req) (api.get="/api/v1/cases/:case_id/report")
}
