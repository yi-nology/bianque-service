// 用户消息气泡：多轮对话里「我说的话」的显性回显——右侧对齐 + 品牌蓝底气泡，
// 运行中排队注入带状态标签（排队中 → 已续跑），让用户明确感知输入已被接收并生效。
import { Tag, Typography } from 'antd';
import { UserOutlined } from '@ant-design/icons';
import type { WireEvent } from '../../types/domain';

export function UserMessage({
  text,
  queued,
  consumed,
  ev,
}: {
  text: string;
  queued: boolean;
  consumed: boolean;
  ev: WireEvent;
}) {
  const t = new Date(ev.occurred_at);
  const time = Number.isNaN(t.getTime()) ? '' : t.toLocaleTimeString();
  return (
    <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
      <div
        style={{
          maxWidth: '76%',
          background: 'rgba(22, 119, 255, 0.14)',
          border: '1px solid rgba(22, 119, 255, 0.4)',
          borderRadius: 10,
          borderTopRightRadius: 2,
          padding: '7px 12px',
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: 6, marginBottom: 2 }}>
          <UserOutlined style={{ fontSize: 12, color: '#1677ff' }} />
          <Typography.Text style={{ fontSize: 12, color: '#1677ff' }}>你</Typography.Text>
          {queued && !consumed && (
            <Tag color="gold" style={{ fontSize: 11, lineHeight: '16px', marginInlineEnd: 0, borderRadius: 4 }}>
              排队中 · 本轮结束后续跑
            </Tag>
          )}
          {queued && consumed && (
            <Tag color="green" style={{ fontSize: 11, lineHeight: '16px', marginInlineEnd: 0, borderRadius: 4 }}>
              已续跑
            </Tag>
          )}
          {time && (
            <Typography.Text type="secondary" style={{ fontSize: 11 }}>
              {time}
            </Typography.Text>
          )}
        </div>
        <div style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word', fontSize: 13 }}>{text}</div>
      </div>
    </div>
  );
}
