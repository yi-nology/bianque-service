// 单步骤节点：agent 名 + 状态图标/Tag + 置信度/证据数/耗时/用量 + 错误 + 执行过程（轮次视图）/本步报告折叠。
import { Card, Collapse, Space, Tag, Typography } from 'antd';
import {
  CheckCircleFilled,
  CloseCircleFilled,
  ExclamationCircleFilled,
  LoadingOutlined,
  MinusCircleOutlined,
} from '@ant-design/icons';
import { useEffect, useRef, useState } from 'react';
import type { StepNodeVM } from '../../types/domain';
import { stepTone } from '../../theme';
import { PlanReportView } from './PlanReportView';
import { RoundFeed } from './ObservationFeed';
import { StepStatusTag } from '../shared/StatusTag';
import { UsageMuted } from '../shared/UsageMuted';
import { useExpertNames } from '../../hooks/useExpertNames';
import { durationText } from '../../utils/datetime';

function StatusIcon({ node }: { node: StepNodeVM }) {
  const s = node.step.status;
  const color = stepTone(s).color;
  if (s === 'succeeded' || s === 'approved') return <CheckCircleFilled style={{ color }} />;
  if (s === 'failed' || s === 'rejected') return <CloseCircleFilled style={{ color }} />;
  if (s === 'expired') return <MinusCircleOutlined style={{ color }} />;
  if (s === 'waiting_approval') return <ExclamationCircleFilled style={{ color }} />;
  return <LoadingOutlined style={{ color }} />;
}

export function StepNode({ node }: { node: StepNodeVM }) {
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
          {node.usage && <UsageMuted usage={node.usage} />}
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
