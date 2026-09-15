// 意图路由卡：target/priority/source + 路由理由 + 决策树（路由链每层 tried/hit/miss 留痕）；
// clarify 路径突出反问 + 可枚举选项（快捷应答：点击预填输入条，确认权在用户）。
// 槽位（plan/action）展示来源与证据——「方案意图来自词表还是 LLM」在卡面直接可见。
// 树默认折叠——排查路由问题时展开：winner 绿、被抢跑分支琥珀（语义面与词表面的分歧
// 取证）、miss 灰，路由为何这么走一目了然。
import { useState } from 'react';
import { Button, Card, Space, Tag, Typography } from 'antd';
import {
  AimOutlined,
  CheckCircleFilled,
  DownOutlined,
  MinusCircleOutlined,
  RightOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import type { ClarifyOption, IntentSlotView, RouteTraceNode } from '../../types/domain';

// 层名中文化（与后端 TraceNode.Layer 词表同源）；未知层原样展示。
const LAYER_NAMES: Record<string, string> = {
  hard: '硬规则',
  disambig: '消歧',
  p0: 'P0 红线',
  llm: 'LLM 语义面',
  keyword: '关键词',
  fallback: 'P6 兜底',
  self: '降级自答',
  dispatch: '派发调整',
  clarify: '澄清衔接',
  plug: '插拔闸门',
  pinned: '粘性直派',
};

// 槽位名中文化（与后端 slots.go 同源）。
const SLOT_NAMES: Record<string, string> = {
  plan: '方案意图',
  action: '交互动作',
  standard_symptom: '症状标准化',
};

// 槽位来源中文化（与后端 Source 词表同源）。
const SLOT_SOURCES: Record<string, string> = {
  'keyword-hard': '硬规则',
  keyword: '词表',
  llm: 'LLM',
  disambig: '消歧',
  clarify: '澄清',
};

function TraceRow(props: { node: RouteTraceNode; prevLayer?: string; last: boolean }) {
  const { node, prevLayer, last } = props;
  const glyph = last ? '└─' : '├─';
  return (
    <div style={{ display: 'flex', alignItems: 'baseline', gap: 6, fontSize: 12, lineHeight: '20px' }}>
      <span className="mono" style={{ width: 72, flexShrink: 0, fontSize: 11, color: 'var(--text-secondary)' }}>
        {node.layer !== prevLayer ? LAYER_NAMES[node.layer] ?? node.layer : ''}
      </span>
      <span className="mono" style={{ flexShrink: 0, fontSize: 11, color: 'var(--text-secondary)' }}>{glyph}</span>
      <span style={{ flexShrink: 0 }}>
        {node.winner ? (
          <CheckCircleFilled style={{ color: '#52c41a', fontSize: 12 }} />
        ) : node.hit ? (
          <WarningOutlined style={{ color: '#faad14', fontSize: 12 }} />
        ) : (
          <MinusCircleOutlined style={{ color: 'var(--text-secondary)', fontSize: 12 }} />
        )}
      </span>
      <span style={{ fontWeight: node.winner ? 600 : 400 }}>
        {node.label}
        {node.detail && (
          <span style={{ color: 'var(--text-secondary)', marginLeft: 6, fontSize: 11 }}>{node.detail}</span>
        )}
      </span>
    </div>
  );
}

function SlotTags({ slots }: { slots: Record<string, IntentSlotView> }) {
  return (
    <Space size={4} wrap>
      {Object.entries(slots).map(([key, s]) => (
        <Tag key={key} style={{ marginRight: 0, fontSize: 11 }}>
          {SLOT_NAMES[key] ?? key}
          <b style={{ marginLeft: 4 }}>{s.value}</b>
          <span style={{ color: 'var(--text-secondary)', marginLeft: 4 }}>
            （{SLOT_SOURCES[s.source] ?? s.source}
            {s.evidence ? `·${s.evidence}` : ''}）
          </span>
        </Tag>
      ))}
    </Space>
  );
}

export function IntentRouteCard(props: {
  target: string;
  priority: string;
  source: string;
  reason: string;
  question: string;
  slots?: Record<string, IntentSlotView>;
  options?: ClarifyOption[];
  onAnswer?: (answer: string) => void;
  trace?: RouteTraceNode[];
}) {
  const { target, priority, source, reason, question, slots, options, onAnswer, trace } = props;
  const [open, setOpen] = useState(false);
  const hasTrace = !!trace && trace.length > 0;
  const showOptions = !!question && !!options && options.length > 0 && !!onAnswer;
  return (
    <Card size="small">
      <Space direction="vertical" size={2} style={{ width: '100%' }}>
        <Space wrap size={6}>
          <AimOutlined style={{ color: '#5b8ff6' }} />
          <b style={{ fontSize: 13 }}>意图路由</b>
          {target && <Tag color="blue" style={{ marginRight: 0 }}>{target}</Tag>}
          {priority && <Tag color="purple" style={{ marginRight: 0 }}>{priority}</Tag>}
          {source && (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              source={source}
            </Typography.Text>
          )}
        </Space>
        {reason && (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {reason}
          </Typography.Text>
        )}
        {slots && <SlotTags slots={slots} />}
        {question && (
          <Typography.Paragraph style={{ marginBottom: 0, fontSize: 13 }}>
            需要澄清：{question}
          </Typography.Paragraph>
        )}
        {showOptions && (
          <Space size={6} wrap style={{ marginTop: 4 }}>
            {options!.map((o) => (
              <Button key={o.label} size="small" onClick={() => onAnswer!(o.label)}>
                {o.label}
                {o.target && (
                  <span style={{ color: 'var(--text-secondary)', marginLeft: 4, fontSize: 11 }}>→ {o.target}</span>
                )}
              </Button>
            ))}
          </Space>
        )}
        {hasTrace && (
          <div style={{ marginTop: 4 }}>
            <Typography.Link style={{ fontSize: 12 }} onClick={() => setOpen(!open)}>
              {open ? <RightOutlined style={{ fontSize: 10 }} /> : <DownOutlined style={{ fontSize: 10 }} />} 决策树
              <span style={{ marginLeft: 4 }}>（{trace!.length} 节点）</span>
            </Typography.Link>
            {open && (
              <div style={{ marginTop: 6 }}>
                {trace!.map((n, i) => (
                  <TraceRow key={i} node={n} prevLayer={i > 0 ? trace![i - 1].layer : undefined} last={i === trace!.length - 1} />
                ))}
              </div>
            )}
          </div>
        )}
      </Space>
    </Card>
  );
}
