// 用户消息气泡：多轮对话里「我说的话」的显性回显——右侧对齐 + 品牌蓝底气泡，
// 运行中排队注入带状态标签（排队中/接管中 → 已续跑，取消后 → 已取消），
// 让用户明确感知输入的接收与去向（含随取消作废的出口，治「排队中」永久卡死）。
import { Tag, Typography } from 'antd';
import { fmtClock } from '../../utils/datetime';
import { AimOutlined, UserOutlined } from '@ant-design/icons';
import type { WireEvent } from '../../types/domain';

const tagStyle = { fontSize: 11, lineHeight: '16px', marginInlineEnd: 0, borderRadius: 4 } as const;

export function UserMessage({
  text,
  queued,
  consumed,
  takeover,
  dropped,
  removed,
  goalContinuation,
  ev,
}: {
  text: string;
  queued: boolean;
  consumed: boolean;
  takeover: boolean;
  dropped: boolean;
  removed: boolean;
  goalContinuation?: number;
  ev: WireEvent;
}) {
  const time = fmtClock(ev.occurred_at);
  const stateTag = (() => {
    if (queued && consumed) return <Tag color="green" style={tagStyle}>已续跑</Tag>;
    if (queued && removed) return <Tag style={tagStyle}>已移除</Tag>;
    if (queued && dropped) return <Tag style={tagStyle}>已取消</Tag>;
    if (queued && takeover) return <Tag color="orange" style={tagStyle}>接管中 · 正在停止当前编排</Tag>;
    if (queued) return <Tag color="gold" style={tagStyle}>排队中 · 本轮结束后续跑</Tag>;
    return null;
  })();
  // 目标续跑合成消息：不是用户说的话——左对齐 + 紫色系系统卡，避免与真实用户输入混淆。
  if (goalContinuation !== undefined) {
    return (
      <div style={{ display: 'flex', justifyContent: 'flex-start' }}>
        <div
          style={{
            maxWidth: '76%',
            background: 'rgba(114, 46, 209, 0.08)',
            border: '1px dashed rgba(114, 46, 209, 0.45)',
            borderRadius: 10,
            borderTopLeftRadius: 2,
            padding: '7px 12px',
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', gap: 6, marginBottom: 2 }}>
            <AimOutlined style={{ fontSize: 12, color: '#722ed1' }} />
            <Typography.Text style={{ fontSize: 12, color: '#722ed1' }}>
              目标续跑 · 第 {goalContinuation} 轮（系统合成消息）
            </Typography.Text>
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
          {stateTag}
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
