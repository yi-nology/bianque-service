import type { ApprovalStatus } from '../domain';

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
  created_at?: string; // RFC3339（列表接口返回；approval_required 事件构造的视图无此字段）
}

// IDL L103-105
export interface DecideResult {
  status: string;
}

// ── 审批列表（跨会话审批中心，IDL ApprovalListView）──
export interface ApprovalListResult {
  items: ApprovalView[];
  total: number;
}
