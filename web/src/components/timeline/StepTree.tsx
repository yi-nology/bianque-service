// 树形视图：buildStepTree 产物 → 递归嵌套渲染（parent_step_id 真实拓扑）。
// 每节点：agent/状态/耗时/用量 + 观测数；与流式视图共享 StepNodeVM 语义。
import { Card, Collapse, Empty, Space, Tag, Typography } from 'antd';
import { ThunderboltOutlined } from '@ant-design/icons';
import type { StepNodeVM, StepTreeVM } from '../../types/domain';
import { stepTone } from '../../theme';
import { RoundFeed } from './ObservationFeed';
import { StepStatusTag } from '../shared/StatusTag';
import { formatTokens } from '../../utils/usage';
import { useExpertNames } from '../../hooks/useExpertNames';

function durationText(node: StepNodeVM): string | null {
  const { started_at, finished_at } = node.step;
  if (!started_at || !finished_at) return null;
  const start = new Date(started_at).getTime();
  const end = new Date(finished_at).getTime();
  if (Number.isNaN(start) || Number.isNaN(end) || end < start) return null;
  const sec = (end - start) / 1000;
  return sec >= 60 ? `${Math.floor(sec / 60)}m${Math.round(sec % 60)}s` : `${sec.toFixed(1)}s`;
}

function statusColor(node: StepNodeVM): string {
  return stepTone(node.step.status).color;
}

function TreeCard({ vm }: { vm: StepTreeVM }) {
  const node = vm.node;
  const s = node.step;
  const duration = durationText(node);
  const agentName = useExpertNames();
  const hasChildren = vm.children.length > 0;
  return (
    <Card
      size="small"
      style={{ borderLeft: `3px solid ${statusColor(node)}`, marginBottom: 8 }}
      styles={{ body: { padding: '8px 12px' } }}
    >
      <Space direction="vertical" size={4} style={{ width: '100%' }}>
        <Space wrap size={6}>
          <b style={{ fontSize: 13 }} title={s.agent_slug || undefined}>
            {s.agent_slug ? agentName(s.agent_slug) : s.step_type}
          </b>
          <StepStatusTag status={s.status} />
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
          {node.observations.length > 0 && (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              观测 {node.observations.length} 条
            </Typography.Text>
          )}
        </Space>
        {s.error && (
          <Typography.Text type="danger" style={{ fontSize: 12 }}>
            {s.error}
          </Typography.Text>
        )}
        {node.observations.length > 0 && (
          <Collapse
            size="small"
            items={[
              {
                key: 'obs',
                label: `执行过程（${node.observations.length}）`,
                children: <RoundFeed items={node.observations} roundUsage={node.roundUsage} />,
              },
            ]}
          />
        )}
        {hasChildren && (
          <div style={{ marginLeft: 16, paddingTop: 4 }}>
            <Typography.Text type="secondary" style={{ fontSize: 11 }}>
              子环节（{vm.children.length}）
            </Typography.Text>
            {vm.children.map((c) => (
              <TreeCard key={c.node.step.id} vm={c} />
            ))}
          </div>
        )}
      </Space>
    </Card>
  );
}

export function StepTree({ roots }: { roots: StepTreeVM[] }) {
  if (roots.length === 0) {
    return <Empty description="暂无环节：等待编排推进或详情回包" style={{ marginTop: 48 }} />;
  }
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
      {roots.map((r) => (
        <TreeCard key={r.node.step.id} vm={r} />
      ))}
    </div>
  );
}
