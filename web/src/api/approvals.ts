// 审批端点：详情 / 决策（L4 需 confirm_phrase 双确认）/ 列表（跨会话审批中心）。
import type {
  ApprovalListView,
  ApprovalView,
  DecideReq,
  DecideView,
} from '../types/api';
import { BASE, get, post } from './client';

export function getApproval(approvalID: string): Promise<ApprovalView> {
  return get(`${BASE}/approvals/${encodeURIComponent(approvalID)}`);
}

export function listApprovals(status: string, limit = 50, offset = 0): Promise<ApprovalListView> {
  const q = new URLSearchParams({ limit: String(limit), offset: String(offset) });
  if (status) q.set('status', status);
  return get(`${BASE}/approvals?${q.toString()}`);
}

export function decide(
  approvalID: string,
  decision: 'approved' | 'rejected',
  confirmPhrase: string,
  note: string,
  scope?: string,
): Promise<DecideView> {
  // 操作者身份服务端取自 JWT 上下文（operatorOf），请求体不再上报（D-2 遗留字段已撤）。
  return post(`${BASE}/approvals/${encodeURIComponent(approvalID)}/decide`, {
    decision,
    note,
    confirm_phrase: confirmPhrase,
    scope: scope || '',
  } satisfies Partial<DecideReq>);
}
