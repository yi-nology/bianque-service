// 全局思维流：跨步骤的思考聚合视图（DeepSeek 思维链的全局版）——按 agent 过滤，
// 展示每条思考的归属环节、轮次与发生时间。数据来自 reasoning 事件（buildThoughtStream）。
import { useMemo, useState } from 'react';
import { fmtClock } from '../../utils/datetime';
import { Empty, Segmented, Typography } from 'antd';
import { BulbOutlined } from '@ant-design/icons';
import { useSessionStore } from '../../store/sessionStore';
import { buildThoughtStream, streamAgents } from '../../utils/thoughtStream';
import { useExpertNames } from '../../hooks/useExpertNames';

export function ThoughtStream() {
  const steps = useSessionStore((s) => s.steps);
  const events = useSessionStore((s) => s.events);
  const agentName = useExpertNames();

  const items = useMemo(() => buildThoughtStream(events, steps), [events, steps]);
  const agents = useMemo(() => streamAgents(items), [items]);
  const [selected, setSelected] = useState<string>('all');
  // 切会话后原过滤的 agent 可能不存在了：失效时自动回落"全部"，避免空列表且无选中态
  const agent = agents.includes(selected) ? selected : 'all';

  const filtered = agent === 'all' ? items : items.filter((i) => i.agent === agent);
  if (items.length === 0) {
    return <Empty description="暂无思考流：等待专家开始推理" style={{ marginTop: 48 }} />;
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
      <div>
        <Segmented
          size="small"
          value={agent}
          onChange={(v) => setSelected(v as string)}
          options={[{ label: `全部 ${items.length}`, value: 'all' }].concat(
            agents.map((a) => ({
              label: `${agentName(a)} ${items.filter((i) => i.agent === a).length}`,
              value: a,
            })),
          )}
        />
      </div>
      {filtered.map((it) => (
        <div
          className="fade-up"
          key={it.key}
          style={{
            borderLeft: '3px solid #5b8ff6',
            padding: '4px 10px',
            background: 'rgba(91,143,246,0.06)',
            borderRadius: 4,
          }}
        >
          <Typography.Text type="secondary" style={{ fontSize: 11 }}>
            <BulbOutlined style={{ marginRight: 4 }} />
            <span title={it.agent}>{agentName(it.agent)}</span>
            {it.iteration !== undefined && ` · 第 ${it.iteration} 轮`}
            <span className="mono" style={{ marginLeft: 8 }}>{fmtClock(it.occurredAt)}</span>
          </Typography.Text>
          <Typography.Paragraph
            italic
            type="secondary"
            style={{ marginBottom: 0, fontSize: 12, whiteSpace: 'pre-wrap' }}
            ellipsis={{ rows: 6, expandable: 'collapsible', symbol: (expanded) => (expanded ? '收起' : '展开') }}
          >
            {it.text}
          </Typography.Paragraph>
        </div>
      ))}
    </div>
  );
}
