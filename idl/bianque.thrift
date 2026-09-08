// bianque.thrift — API 契约唯一事实源
// 变更流程：改本文件 → `make idl`（hz model 再生成）→ git diff 即评审材料
// 例外（custom 路由，不走 IDL）：GET /sessions/:id/events（SSE）、
// GET /cases/:case_id/report（Markdown 直出）、/console（静态页）

namespace go model

// ── 会话 ──

struct SessionSummary {
    1: string session_id          (api.json="session_id")
    2: string case_id             (api.json="case_id")
    3: string status              (api.json="status")
    4: string title               (api.json="title")
}

struct ListSessionSummaries {
    1: list<SessionSummary> sessions (api.json="sessions")
}

struct CreateSessionReq {
    1: string entry               (api.json="entry")
    2: required string input      (api.json="input")
    3: string host                (api.json="host")
}

struct CreateSessionData {
    1: string session_id          (api.json="session_id")
    2: string case_id             (api.json="case_id")
}

struct InjectInputReq {
    1: required string text       (api.json="text")
}

struct InjectInputData {
    1: string session_id          (api.json="session_id")
    2: string status              (api.json="status")
}

// ── 审批 ──

struct DecideReq {
    1: required string decision       (api.json="decision")
    2: string operator                (api.json="operator")
    3: string note                    (api.json="note")
    4: string confirm_phrase          (api.json="confirm_phrase")
}

struct DecideData {
    1: string status                  (api.json="status")
}

service BianqueAPI {
    // 会话列表（最近 20 条）
    ListSessionSummaries ListSessions() (api.get="/api/v1/sessions")

    // 会话详情（含环节树）
    SessionDetail GetSession(1: string session_id) (api.get="/api/v1/sessions/:session_id")

    // 审批单详情
    string GetApproval(1: string approval_id) (api.get="/api/v1/approvals/:approval_id")

    // 创建会话（报障/巡检入口）
    CreateSessionData CreateSession(1: CreateSessionReq req) (api.post="/api/v1/sessions")

    // 注入输入（多轮续跑；终态会话可重新触发）
    InjectInputData InjectInput(1: string session_id, 2: InjectInputReq req) (api.post="/api/v1/sessions/:session_id/input")

    // 审批决策（approved|rejected；L4 需 confirm_phrase 两次）
    DecideData Decide(1: string approval_id, 2: DecideReq req) (api.post="/api/v1/approvals/:approval_id/decide")
}

// GET /sessions/:id（详情+环节树）、GET /sessions/:id/events（SSE）、
// GET /cases/:case_id/report（Markdown）、GET /approvals/:id、/console —— custom 路由。
