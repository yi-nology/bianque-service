// API wire 类型 —— 与 idl/bianque.thrift 一一对应（改 IDL 必须同步改本文件）。
import type {
  ApprovalStatus,
  SessionStatus,
  StepStatus,
} from './domain';

// 信封（biz/router/handlers/middleware.go SuccessResp/Fail 的统一包裹）。
export interface Envelope<T> {
  code: number;
  message: string;
  data: T;
}

// IDL L11-22
export interface SessionView {
  session_id: string;
  case_id: string;
  owner: string;
  entry: string;
  host: string;
  status: SessionStatus;
  current_step: string;
  title: string;
  final_report: string;
  trace_id: string;
}

// IDL L24-30 + report 字段（protocol.Report JSON 串；空=未产出）
export interface StepView {
  id: number;
  agent_slug: string;
  step_type: string;
  status: StepStatus;
  error: string;
  report?: string;
}

// IDL L32-35
export interface SessionDetail {
  session: SessionView;
  steps: StepView[];
}

// IDL L37-42
export interface SessionSummary {
  session_id: string;
  case_id: string;
  status: SessionStatus;
  title: string;
}

// IDL L44-46
export interface ListSessionsResult {
  sessions: SessionSummary[];
}

// IDL L56-59
export interface CreateSessionResult {
  session_id: string;
  case_id: string;
}

// IDL L66-69
export interface InjectInputResult {
  session_id: string;
  status: string;
}

// IDL L78-93（plan_report / llm_risk_assessment 为 JSON 串，见 utils/planReport.ts）
export interface ApprovalView {
  approval_id: string;
  case_id: string;
  status: ApprovalStatus;
  request_type: string;
  risk_level: number;
  decision_note: string;
  session_id: string;
  llm_risk_assessment: string;
  plan_report: string;
  expires_at: string; // RFC3339
  l4_first_at?: string | null;
  decided_by: string;
  decided_at?: string | null;
}

// IDL L103-105
export interface DecideResult {
  status: string;
}
