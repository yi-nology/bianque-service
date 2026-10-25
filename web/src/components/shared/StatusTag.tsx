// 状态词表唯一出处：会话/步骤状态 → antd Tag 颜色与中文文案。
import { Tag } from 'antd';

const SESSION_COLORS: Record<string, string> = {
  created: 'default',
  running: 'processing',
  waiting_approval: 'warning',
  succeeded: 'success',
  failed: 'error',
  timed_out: 'error',
  cancelled: 'default',
};

// 会话状态标签词表（**导出**：非标签面（命令面板等纯文本位）也用人话，不再直出
// 英文枚举——批次四百四十七）。未知取值原样透出（协议新增档位不会显示空白）。
export const SESSION_LABELS: Record<string, string> = {
  created: '已创建',
  running: '运行中',
  waiting_approval: '待审批',
  succeeded: '已完成',
  failed: '失败',
  timed_out: '已超时',
  cancelled: '已取消',
};

const STEP_COLORS: Record<string, string> = {
  created: 'default',
  running: 'processing',
  waiting_approval: 'warning',
  approved: 'success',
  rejected: 'error',
  expired: 'default',
  succeeded: 'success',
  failed: 'error',
  interrupted: 'warning',
};

const STEP_LABELS: Record<string, string> = {
  created: '已创建',
  running: '执行中',
  waiting_approval: '待审批',
  approved: '已批准',
  rejected: '已驳回',
  expired: '已超时',
  succeeded: '已完成',
  failed: '失败',
  interrupted: '已中断',
};

// sessionStatusPlain 会话状态的人话（纯文本位用；标签位用 SessionStatusTag）。
export function sessionStatusPlain(status?: string | null, fallback = ''): string {
  if (!status) return fallback;
  return SESSION_LABELS[status] ?? status;
}

export function SessionStatusTag({ status }: { status: string }) {
  return (
    <Tag color={SESSION_COLORS[status] ?? 'default'}>
      {SESSION_LABELS[status] ?? status}
    </Tag>
  );
}

// 审批状态（bq_approval.status）词表：short=列表/标签面短词，long=审批卡详释。
// 此前 ApprovalsView 与 ApprovalCard 两份拷贝已在 expired 文案上漂移（已过期 vs
// 已超时自动驳回），本表即收敛点。
export const APPROVAL_STATUS_VIEW: Record<string, { color: string; short: string; long: string }> = {
  pending: { color: 'warning', short: '待审批', long: '待审批' },
  approved: { color: 'success', short: '已批准', long: '已批准' },
  rejected: { color: 'error', short: '已驳回', long: '已驳回' },
  expired: { color: 'default', short: '已超时', long: '已超时自动驳回（未批不执行）' },
  cancelled: { color: 'default', short: '已取消', long: '已取消' },
};

export function ApprovalStatusTag({ status }: { status: string }) {
  const st = APPROVAL_STATUS_VIEW[status] ?? { color: 'default', short: status };
  return (
    <Tag color={st.color} style={{ marginRight: 0 }}>
      {st.short}
    </Tag>
  );
}

export function StepStatusTag({ status }: { status: string }) {
  return (
    <Tag color={STEP_COLORS[status] ?? 'default'} style={{ marginRight: 0 }}>
      {STEP_LABELS[status] ?? status}
    </Tag>
  );
}
