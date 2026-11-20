// 单步骤节点：agent 名 + 状态图标/Tag + 置信度/证据数/耗时/用量 + 错误 + 执行过程（轮次视图）/本步报告折叠。
import { App as AntApp, Button, Card, Collapse, Space, Tag, Tooltip, Typography } from 'antd';
import {
  CheckCircleFilled,
  CopyOutlined,
  CloseCircleFilled,
  ExclamationCircleFilled,
  LoadingOutlined,
  MinusCircleOutlined,
} from '@ant-design/icons';
import { memo, useEffect, useRef, useState } from 'react';
import { copyText } from '../../utils/clipboard';
import { confidencePlain } from '../../utils/vocab';
import type { StepNodeVM } from '../../types/domain';
import { stepTone } from '../../theme';
import { PlanReportView } from './PlanReportView';
import { RoundFeed, obsEqual } from './ObservationFeed';
import { useRunningPanels } from './useRunningPanels';
import { StepStatusTag } from '../shared/StatusTag';
import { UsageMuted } from '../shared/UsageMuted';
import { useExpertNames } from '../../hooks/useExpertNames';
import { durationText } from '../../utils/datetime';
import { usageEqual } from '../../utils/usage';

function StatusIcon({ node }: { node: StepNodeVM }) {
  const s = node.step.status;
  const color = stepTone(s).color;
  if (s === 'succeeded' || s === 'approved') return <CheckCircleFilled style={{ color }} />;
  if (s === 'failed' || s === 'rejected') return <CloseCircleFilled style={{ color }} />;
  if (s === 'expired') return <MinusCircleOutlined style={{ color }} />;
  if (s === 'waiting_approval') return <ExclamationCircleFilled style={{ color }} />;
  return <LoadingOutlined style={{ color }} />;
}

// roundUsage 值相等（按轮次键逐档比较）。
function roundUsageEqual(a?: StepNodeVM['roundUsage'], b?: StepNodeVM['roundUsage']): boolean {
  if (a === b) return true;
  if (!a || !b) return false;
  const ka = Object.keys(a);
  const kb = Object.keys(b);
  if (ka.length !== kb.length) return false;
  return ka.every((k) => usageEqual(a[+k], b[+k]));
}

// 值相等判定：流式期 buildTimeline 全量重建 VM（引用全变），逐字段值比较才能真正跳过
// 未变环节卡——ObservationFeed 行级 memo 的同款缓解，此处覆盖步骤卡本体（10 次/秒
// 全量重渲是长会话流式卡顿的主源）。
function stepNodeEqual(a: { node: StepNodeVM }, b: { node: StepNodeVM }): boolean {
  const x = a.node;
  const y = b.node;
  const sx = x.step;
  const sy = y.step;
  return (
    sx.status === sy.status &&
    sx.agent_slug === sy.agent_slug &&
    sx.step_type === sy.step_type &&
    sx.started_at === sy.started_at &&
    sx.finished_at === sy.finished_at &&
    sx.error === sy.error &&
    sx.report === sy.report &&
    x.confidence === y.confidence &&
    x.evidenceCount === y.evidenceCount &&
    x.label === y.label &&
    usageEqual(x.usage, y.usage) &&
    roundUsageEqual(x.roundUsage, y.roundUsage) &&
    x.observations.length === y.observations.length &&
    x.observations.every((o, i) => obsEqual(o, y.observations[i]))
  );
}

export const StepNode = memo(function StepNode({ node }: { node: StepNodeVM }) {
  const { message } = AntApp.useApp();
  const s = node.step;
  const duration = durationText(node.step.started_at, node.step.finished_at);
  const agentName = useExpertNames();
  const displayName = s.agent_slug ? agentName(s.agent_slug) : s.step_type;

  // 状态跃迁反馈：running → 终态时卡片闪一次绿/红光（CSS animation 播完自动停，超时兜底清理）。
  const prevStatus = useRef(s.status);
  const [flashCls, setFlashCls] = useState('');
  useEffect(() => {
    const prev = prevStatus.current;
    prevStatus.current = s.status;
    if (prev !== 'running' || (s.status !== 'succeeded' && s.status !== 'failed')) return;
    setFlashCls(s.status === 'succeeded' ? 'step-flash-success' : 'step-flash-error');
    const t = setTimeout(() => setFlashCls(''), 950);
    return () => clearTimeout(t);
  }, [s.status]);
  const cardCls = [s.status === 'running' && 'step-running', flashCls].filter(Boolean).join(' ');
  // 对话进行时思考可见（批次六百一十九）：运行中自动展开「执行过程」，终态自动收起；
  // 用户手动开合后不再被状态跃迁改写。
  const running = s.status === 'running' || s.status === 'created';
  const panels = useRunningPanels(running);
  const collapseItems = [
    node.observations.length > 0 && {
      key: 'obs',
      label: `执行过程（${node.observations.length}）`,
      children: <RoundFeed items={node.observations} roundUsage={node.roundUsage} />,
    },
    s.report && {
      key: 'report',
      label: '本步结果',
      children: <PlanReportView raw={s.report} />,
    },
  ].filter(Boolean) as { key: string; label: string; children: React.ReactNode }[];

  return (
    <Card size="small" className={cardCls || undefined}>
      <Space direction="vertical" size={4} style={{ width: '100%' }}>
        <Space wrap size={6}>
          <StatusIcon node={node} />
          <b style={{ fontSize: 13 }} title={s.agent_slug || undefined}>
            {displayName}
          </b>
          {node.label && (
            <Tag color="blue" style={{ marginRight: 0 }}>
              {node.label}
            </Tag>
          )}
          <StepStatusTag status={s.status} />
          {node.retries && (
            <Tag color="orange" style={{ marginRight: 0 }} title={node.retries.errors.join('\n')}>
              重试 {node.retries.count} 次后成功
            </Tag>
          )}
          {node.confidence && (
            <Tag color="cyan" style={{ marginRight: 0 }}>
              置信度 {confidencePlain(node.confidence, node.confidence)}
            </Tag>
          )}
          {node.evidenceCount !== undefined && (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              证据 {node.evidenceCount} 条
            </Typography.Text>
          )}
          {duration && (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              耗时 {duration}
            </Typography.Text>
          )}
          {node.usage && <UsageMuted usage={node.usage} />}
        </Space>
        {s.error && (
          <Tooltip title={s.error}>
            <Typography.Text
              type="danger"
              style={{ fontSize: 12, display: 'inline-flex', alignItems: 'center', gap: 4, maxWidth: '100%' }}
            >
              <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', textDecoration: 'underline dotted' }}>
                {s.error}
              </span>
              <Button
                type="text"
                size="small"
                icon={<CopyOutlined style={{ fontSize: 11 }} />}
                style={{ minWidth: 20, height: 18, padding: 0 }}
                aria-label="复制错误详情"
                onClick={() => void copyText(s.error ?? '').then(() => message.success('错误详情已复制'))}
              />
            </Typography.Text>
          </Tooltip>
        )}
        {collapseItems.length > 0 && (
          <Collapse size="small" items={collapseItems} activeKey={panels.activeKey} onChange={panels.onChange} />
        )}
      </Space>
    </Card>
  );
}, stepNodeEqual);
