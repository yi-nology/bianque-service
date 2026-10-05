// AuditItemView 审计行视图（审计页与总览 recent_audit 共用——此前同名定义两份，2026-10-04 收敛）。
export interface AuditItemView {
  id: number;
  type: string;
  level: string;
  payload: string; // JSON 字符串（服务端已脱敏；总览面直传同一视图）
  created_at: string;
}

export interface ListAuditResult {
  items: AuditItemView[];
}
