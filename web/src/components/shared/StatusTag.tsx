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
};

export function SessionStatusTag({ status }: { status: string }) {
  return (
    <Tag color={SESSION_COLORS[status] ?? 'default'}>
      {SESSION_LABELS[status] ?? status}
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
