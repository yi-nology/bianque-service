// 管理操作审计 API（批次二百七十一，消费批266 bq_audit_log 哈希链面；admin-only）。
// 与 api/credentials.ts 的 listAudit（bq_event 运行过程面）是两个数据面，勿混。
// 类型单源：IDL 生成件（types/api/audit.ts，idl/audit.thrift）。
import type { AuditLogListView, ListAuditLogReq, VerifyAuditLogView } from '../types/api';
import { BASE, get } from './client';

export type { AuditLogItemView, VerifyAuditLogView } from '../types/api';

// IDL ListAuditLogReq 全键必填（wire 空串/0=不过滤）；前端收窄 Partial，空值不进 query。
export function listAuditLogs(params: Partial<ListAuditLogReq>): Promise<AuditLogListView> {
  const q = new URLSearchParams();
  Object.entries(params).forEach(([k, v]) => {
    if (v !== undefined && v !== '' && v !== 0) q.set(k, String(v));
  });
  return get(`${BASE}/audit-log?${q.toString()}`);
}

// verifyAuditLog 链完整性校验（fromId 0=从链头；genesis_anchored 透出完整证明/截断降级语义）。
export function verifyAuditLog(fromId = 0): Promise<VerifyAuditLogView> {
  return get(`${BASE}/audit-log/verify${fromId > 0 ? `?from_id=${fromId}` : ''}`);
}
