// 审批端点：详情 / 决策（L4 需 confirm_phrase 双确认）。
import type { ApprovalView, DecideResult } from '../types/api';
import { BASE, get, post } from './client';

export function getApproval(approvalID: string): Promise<ApprovalView> {
  return get(`${BASE}/approvals/${encodeURIComponent(approvalID)}`);
}

export function decide(
  approvalID: string,
  decision: 'approved' | 'rejected',
  operator: string,
  confirmPhrase: string,
  note: string,
): Promise<DecideResult> {
  return post(`${BASE}/approvals/${encodeURIComponent(approvalID)}/decide`, {
    decision,
    operator,
    note,
    confirm_phrase: confirmPhrase,
  });
}
