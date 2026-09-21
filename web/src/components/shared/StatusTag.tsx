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

const SESSION_LABELS: Record<string, string> = {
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
