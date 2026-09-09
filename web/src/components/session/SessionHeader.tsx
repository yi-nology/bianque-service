// 会话元信息条：状态 + 标题 + case_id / 入口 / 主机（不可滚动区）。
import { Space, Typography } from 'antd';
import type { SessionView } from '../../types/api';
import { SessionStatusTag } from '../shared/StatusTag';

export function SessionHeader({ session }: { session: SessionView }) {
  return (
    <div style={{ padding: '10px 16px', borderBottom: '1px solid #2c3245' }}>
      <Space wrap>
        <SessionStatusTag status={session.status} />
        <b>{session.title || session.case_id}</b>
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          <Typography.Text code copyable={{ tooltips: ['复制 case_id', '已复制'] }} className="mono" style={{ fontSize: 11 }}>
            {session.case_id}
          </Typography.Text>{' '}
          · 入口 {session.entry} · 主机 {session.host || '—'}
        </Typography.Text>
      </Space>
    </div>
  );
}
