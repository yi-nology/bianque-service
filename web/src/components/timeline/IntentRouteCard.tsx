// 意图路由卡：默认卡面只说人话——「已路由到谁 · 一句话依据」（spec 2026-09-19-console-workbench-simplify）。
// 路由 slug 原值、优先级、槽位证据、决策树（每层 tried/hit/miss 留痕：winner 绿、被抢跑琥珀、
// miss 灰）全部收进「路由详情」折叠——排查路由问题时展开，日常阅读零引擎词。
// clarify 路径的反问 + 可枚举选项必须留在卡面（用户交互点）：点击预填输入条，确认权在用户。
import { useState } from 'react';
import { Button, Card, Space, Tag, Typography } from 'antd';
import {
  AimOutlined,
  CheckCircleFilled,
  DownOutlined,
  MinusCircleOutlined,
  RightOutlined,
  ToolOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import type { ClarifyOption, CredentialGuideCard, IntentSlotView, RouteTraceNode } from '../../types/domain';

// 层名中文化（与后端 TraceNode.Layer 词表同源）；未知层原样展示。
const LAYER_NAMES: Record<string, string> = {
  hard: '硬规则',
  disambig: '消歧',
  p0: 'P0 红线',
  semantic: '语义向量',
  llm: 'LLM 语义面',
  keyword: '关键词',
  fallback: 'P6 兜底',
  self: '降级自答',
  dispatch: '派发调整',
  clarify: '澄清衔接',
  plug: '插拔闸门',
  pinned: '粘性直派',
  mode: '模式判定',
  memory: '记忆先读',
};

// 路由依据人话化（与后端 IntentRoute.Source 词表同源：keyword|keyword-hard|disambig|fallback|llm|decision|clarify|pinned）。
const SOURCE_PLAIN: Record<string, string> = {
  keyword: '依据症状关键词',
  'keyword-hard': '依据症状关键词',
  llm: '依据语义理解',
  decision: '依据决策模型判定',
  semantic: '依据语义向量匹配',
  disambig: '经追问确认',
  clarify: '经追问确认',
  pinned: '指定专家处理',
  fallback: '未明确匹配，按通用流程处理',
  mode: '对话模式判定',
  entry: '健康检查入口',
  memory_hint: '沿用同主机近期经验',
};

// 自主面调整徽标（批次一百六十一，与后端 Decision.Autonomy 词表同源）：反问被压缩/
// 经验路由接管在卡面显形——「引擎替用户做了假设」必须可见可审。未知值原样展示。
const AUTONOMY_TAGS: Record<string, { color: string; label: string }> = {
  clarify_auto: { color: 'orange', label: '自主压缩 · 自动消解' },
  term_skipped: { color: 'orange', label: '自主压缩 · 跳过反问' },
  memory_hint: { color: 'geekblue', label: '记忆先读 · 同主机经验' },
};

// 轨道徽标（字段批次一百九十六 R3，消费显形批次二百四十一，与后端 DecisionTrack
// 词表同源）：双轨分界「有无确定性承接」的落点侧口径——deterministic=领域专家/链
// 确定性承接，general=通用轨（顾问/自答/websearch 调研）。误路由复盘的第一眼锚点。
const TRACK_TAGS: Record<string, { color: string; label: string }> = {
  deterministic: { color: 'geekblue', label: '确定性轨' },
  general: { color: 'purple', label: '通用轨' },
};

// 槽位名中文化（与后端 slots.go 同源）。
const SLOT_NAMES: Record<string, string> = {
  plan: '方案意图',
  action: '交互动作',
  standard_symptom: '症状标准化',
  task_nature: '任务性质',
};

// 槽位值中文化（批次一百八十四；仅枚举槽需要，与后端 TaskNature 取值同源）。
const SLOT_VALUE_LABELS: Record<string, Record<string, string>> = {
  task_nature: { execute: '执行', assess: '评估咨询', answer: '问答' },
};

// 槽位来源中文化（与后端 Source 词表同源）。
const SLOT_SOURCES: Record<string, string> = {
  'keyword-hard': '硬规则',
  keyword: '词表',
  llm: 'LLM',
  disambig: '消歧',
  clarify: '澄清',
  rule: '规则',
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
          <b style={{ marginLeft: 4 }}>{SLOT_VALUE_LABELS[key]?.[s.value] ?? s.value}</b>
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
  autonomy?: string;
  slots?: Record<string, IntentSlotView>;
  options?: ClarifyOption[];
  guide?: CredentialGuideCard;
  onAnswer?: (answer: string) => void;
  trace?: RouteTraceNode[];
  track?: string;
}) {
  const { target, priority, source, reason, question, autonomy, slots, options, guide, onAnswer, trace, track } = props;
  const [open, setOpen] = useState(false);
  const hasTrace = !!trace && trace.length > 0;
  const hasDetail = hasTrace || !!target || !!priority || !!slots;
  const showOptions = !!question && !!options && options.length > 0 && !!onAnswer;
  const plainSource = SOURCE_PLAIN[source];
  const autonomyTag = autonomy ? AUTONOMY_TAGS[autonomy] ?? { color: 'default', label: autonomy } : undefined;
  const trackTag = track ? TRACK_TAGS[track] ?? { color: 'default', label: track } : undefined;
  // self/websearch 不是专家：回落「意图分析」卡面，不渲染「已路由到 self 专家」误导句
  const isConcept = target === 'self' || target === 'platform/websearch';
  const shortTarget = target && !isConcept ? target.split('/').pop() : '';

  return (
    <Card size="small">
      <Space direction="vertical" size={2} style={{ width: '100%' }}>
        <Space wrap size={6}>
          <AimOutlined style={{ color: 'var(--fn-color-brand)' }} />
          {shortTarget ? (
            <span style={{ fontSize: 13 }}>
              已路由到 <b>{shortTarget}</b> 专家
              {plainSource && (
                <Typography.Text type="secondary" style={{ fontSize: 12, marginLeft: 6 }}>
                  {plainSource}
                </Typography.Text>
              )}
            </span>
          ) : (
            <b style={{ fontSize: 13 }}>意图分析{plainSource ? ` · ${plainSource}` : ''}</b>
          )}
          {autonomyTag && (
            <Tag color={autonomyTag.color} style={{ marginRight: 0, fontSize: 11 }}>
              {autonomyTag.label}
            </Tag>
          )}
          {trackTag && (
            <Tag color={trackTag.color} style={{ marginRight: 0, fontSize: 11 }}>
              {trackTag.label}
            </Tag>
          )}
        </Space>
        {reason && (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {reason}
          </Typography.Text>
        )}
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
        {/* 接入引导卡（批次一百八十六）：凭证配置构式出卡——候选类型深链凭证页「用一句话
            创建」（?nl= 预填对话话术&type= 预选类型），配置动作收口在表单人工确认。 */}
        {guide && (
          <div style={{ marginTop: 4 }}>
            <Space size={6} align="baseline" wrap>
              <ToolOutlined style={{ color: 'var(--fn-color-brand)' }} />
              <Typography.Text style={{ fontSize: 13 }}>{guide.hint}</Typography.Text>
            </Space>
            <Space size={6} wrap style={{ marginTop: 6 }}>
              {guide.types.map((t) => {
                const params = new URLSearchParams();
                if (guide.input) params.set('nl', guide.input);
                params.set('type', t.name);
                return (
                  <a key={t.name} href={`#/credentials?${params.toString()}`}>
                    <Button size="small" type="primary" ghost>
                      配置「{t.title}」
                    </Button>
                  </a>
                );
              })}
            </Space>
          </div>
        )}
        {hasDetail && (
          <div style={{ marginTop: 4 }}>
            <Typography.Link style={{ fontSize: 12 }} onClick={() => setOpen(!open)}>
              {open ? <RightOutlined style={{ fontSize: 10 }} /> : <DownOutlined style={{ fontSize: 10 }} />} 路由详情
              {hasTrace && <span style={{ marginLeft: 4 }}>（决策树 {trace!.length} 节点）</span>}
            </Typography.Link>
            {open && (
              <div style={{ marginTop: 6 }}>
                <Space wrap size={6} style={{ marginBottom: slots ? 4 : 6 }}>
                  {target && <Tag color="blue" style={{ marginRight: 0 }}>{target}</Tag>}
                  {priority && <Tag color="purple" style={{ marginRight: 0 }}>{priority}</Tag>}
                  {source && (
                    <Typography.Text type="secondary" className="mono" style={{ fontSize: 11 }}>
                      source={source}
                    </Typography.Text>
                  )}
                </Space>
                {slots && <div style={{ marginBottom: hasTrace ? 6 : 0 }}><SlotTags slots={slots} /></div>}
                {hasTrace &&
                  trace!.map((n, i) => (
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
