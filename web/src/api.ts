// bianque API 契约的 TS 映射（与 idl/bianque.thrift 及 custom 路由一一对应）。

const BASE = '/api/v1';

export function token(): string {
  return localStorage.getItem('bianque_token') ?? '';
}

export function operator(): string {
  return localStorage.getItem('bianque_operator') || 'interactive-user';
}

export function headers(extra?: Record<string, string>): Record<string, string> {
  const h: Record<string, string> = { 'Content-Type': 'application/json', ...extra };
  const t = token();
  if (t) h['Authorization'] = `Bearer ${t}`;
  const op = localStorage.getItem('bianque_operator');
  if (op) h['X-Operator'] = op;
  return h;
}

export class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

async function j<T>(url: string, opt?: RequestInit): Promise<T> {
  const r = await fetch(url, { ...opt, headers: headers(opt?.headers as Record<string, string>) });
  if (r.status === 401) throw new ApiError(401, '未鉴权：请先配置 JWT（bianque -mint <user>）');
  const body = await r.json().catch(() => ({ code: r.status, message: r.statusText }));
  if (body.code !== 0) throw new ApiError(body.code ?? r.status, body.message ?? '请求失败');
  return body.data as T;
}

// ── 领域类型 ──

export interface SessionSummary {
  session_id: string;
  case_id: string;
  status: string;
  title: string;
}

export interface StepView {
  id: number;
  agent_slug: string;
  step_type: string;
  status: string;
  error: string;
}

export interface SessionView {
  session_id: string;
  case_id: string;
  entry: string;
  host: string;
  status: string;
  current_step: string;
  title: string;
  final_report: string;
}

export interface StepRow {
  id: number;
  agent_slug: string;
  step_type: string;
  status: string;
  error: string;
}

export interface SessionDetail {
  session: SessionView;
  steps: StepRow[];
}

export interface ApprovalView {
  approval_id: string;
  case_id: string;
  session_id?: string;
  status: string;
  request_type: string;
  risk_level: number;
  llm_risk_assessment?: unknown;
  plan_report?: string | Record<string, unknown>;
  expires_at: string;
  l4_first_at?: string | null;
  decided_by?: string;
  decision_note?: string;
}

// ── 会话 ──

export function listSessions(): Promise<{ sessions: SessionSummary[] }> {
  return j(`${BASE}/sessions`);
}

export function createSession(input: string, host: string, entry = 'incident'): Promise<{ session_id: string; case_id: string }> {
  return j(`${BASE}/sessions`, {
    method: 'POST',
    body: JSON.stringify({ entry, input, host }),
  });
}

export function getSession(sessionID: string): Promise<SessionDetail> {
  return j(`${BASE}/sessions/${sessionID}`);
}

export function injectInput(sessionID: string, text: string): Promise<{ session_id: string }> {
  return j(`${BASE}/sessions/${sessionID}/input`, {
    method: 'POST',
    body: JSON.stringify({ text }),
  });
}

// ── 审批 ──

export function getApproval(approvalID: string): Promise<ApprovalView> {
  return j(`${BASE}/approvals/${approvalID}`);
}

export function decide(
  approvalID: string,
  decision: 'approved' | 'rejected',
  operator: string,
  confirmPhrase: string,
): Promise<{ status: string }> {
  return j(`${BASE}/approvals/${approvalID}/decide`, {
    method: 'POST',
    body: JSON.stringify({ decision, operator, note: '', confirm_phrase: confirmPhrase }),
  });
}

export function getCaseReport(caseID: string): Promise<string> {
  return fetch(`${BASE}/cases/${caseID}/report`, { headers: headers() }).then((r) => {
    if (!r.ok) throw new ApiError(r.status, '报告获取失败');
    return r.text();
  });
}
