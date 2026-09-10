// 单步骤节点：agent 名 + 状态图标/Tag + 置信度/证据数/耗时/用量 + 错误 + 执行过程（轮次视图）/本步报告折叠。
import { Card, Collapse, Space, Tag, Typography } from 'antd';
import {
  CheckCircleFilled,
  CloseCircleFilled,
  ExclamationCircleFilled,
  LoadingOutlined,
  MinusCircleOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import { useEffect, useRef, useState } from 'react';
import type { StepNodeVM } from '../../types/domain';
import { stepTone } from '../../theme';
import { PlanReportView } from './PlanReportView';
import { RoundFeed } from './ObservationFeed';
import { StepStatusTag } from '../shared/StatusTag';
import { formatTokens } from '../../utils/usage';

function StatusIcon({ node }: { node: StepNodeVM }) {
  const s = node.step.status;
  const color = stepTone(s).color;
  if (s === 'succeeded' || s === 'approved') return <CheckCircleFilled style={{ color }} />;
  if (s === 'failed' || s === 'rejected') return <CloseCircleFilled style={{ color }} />;
  if (s === 'expired') return <MinusCircleOutlined style={{ color }} />;
  if (s === 'waiting_approval') return <ExclamationCircleFilled style={{ color }} />;
  return <LoadingOutlined style={{ color }} />;
}

// 环节耗时（起止时间来自详情骨架；进行中不显示）。
function durationText(node: StepNodeVM): string | null {
  const { started_at, finished_at } = node.step;
  if (!started_at || !finished_at) return null;
  const start = new Date(started_at).getTime();
  const end = new Date(finished_at).getTime();
  if (Number.isNaN(start) || Number.isNaN(end) || end < start) return null;
  const sec = (end - start) / 1000;
  return sec >= 60 ? `${Math.floor(sec / 60)}m${Math.round(sec % 60)}s` : `${sec.toFixed(1)}s`;
}

export function StepNode({ node }: { node: StepNodeVM }) {
  const s = node.step;
  const duration = durationText(node);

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
  const collapseItems = [
    node.observations.length > 0 && {
      key: 'obs',
      label: `执行过程（${node.observations.length}）`,
      children: <RoundFeed items={node.observations} roundUsage={node.roundUsage} />,
    },
    s.report && {
      key: 'report',
      label: '本步结果（report）',
      children: <PlanReportView raw={s.report} />,
    },
  ].filter(Boolean) as { key: string; label: string; children: React.ReactNode }[];

  return (
    <Card size="small" className={cardCls || undefined}>
      <Space direction="vertical" size={4} style={{ width: '100%' }}>
        <Space wrap size={6}>
          <StatusIcon node={node} />
          <b style={{ fontSize: 13 }}>{s.agent_slug || s.step_type}</b>
          <StepStatusTag status={s.status} />
          {node.confidence && (
            <Tag color="cyan" style={{ marginRight: 0 }}>
              置信度 {node.confidence}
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
          {node.usage && (node.usage.prompt > 0 || node.usage.completion > 0 || node.usage.calls > 0) && (
            <Tag style={{ marginRight: 0 }} icon={<ThunderboltOutlined />} className="mono">
              {formatTokens(node.usage.prompt)}+{formatTokens(node.usage.completion)} tok · {node.usage.calls} 次调用
              {node.usage.costUsd !== undefined && node.usage.costUsd > 0 && ` · ≈$${node.usage.costUsd.toFixed(4)}`}
            </Tag>
          )}
        </Space>
        {s.error && (
          <Typography.Text type="danger" style={{ fontSize: 12 }}>
            {s.error}
          </Typography.Text>
        )}
        {collapseItems.length > 0 && <Collapse size="small" items={collapseItems} />}
      </Space>
    </Card>
  );
}
