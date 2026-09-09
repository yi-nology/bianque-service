// 单步骤节点：agent 名 + 状态图标/Tag + 置信度/证据数 + 错误 + 执行过程/本步报告折叠。
import { Card, Collapse, Space, Tag, Typography } from 'antd';
import {
  CheckCircleFilled,
  CloseCircleFilled,
  ExclamationCircleFilled,
  LoadingOutlined,
  MinusCircleOutlined,
} from '@ant-design/icons';
import type { StepNodeVM } from '../../types/domain';
import { stepTone } from '../../theme';
import { PlanReportView } from './PlanReportView';
import { ObservationFeed } from './ObservationFeed';
import { StepStatusTag } from '../shared/StatusTag';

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
  const collapseItems = [
    node.observations.length > 0 && {
      key: 'obs',
      label: `执行过程（${node.observations.length}）`,
      children: <ObservationFeed items={node.observations} />,
    },
    s.report && {
      key: 'report',
      label: '本步结果（report）',
      children: <PlanReportView raw={s.report} />,
    },
  ].filter(Boolean) as { key: string; label: string; children: React.ReactNode }[];

  return (
    <Card size="small">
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
