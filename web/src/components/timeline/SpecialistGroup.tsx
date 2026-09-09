// 并行专家组：depth 相同的连续子步骤折叠为网格卡片——"多专家会诊"的核心观感。
// 网格下方合并展示整组执行过程流与各成员报告。
import { Card, Collapse, Space, Typography } from 'antd';
import { stepTone } from '../../theme';
import type { StepNodeVM } from '../../types/domain';
import { PlanReportView } from './PlanReportView';
import { ObservationFeed } from './ObservationFeed';

function shortName(slug: string): string {
  return slug.replace(/^specialists\//, '').replace(/^platform\//, '');
}

function StatusDot({ node }: { node: StepNodeVM }) {
  const spinning = node.step.status === 'running' || node.step.status === 'created';
  return (
    <span
      style={{
        width: 8,
        height: 8,
        borderRadius: '50%',
        background: stepTone(node.step.status).color,
        flexShrink: 0,
        opacity: spinning ? 0.6 : 1,
      }}
    />
  );
}

function StepCell({ node }: { node: StepNodeVM }) {
  const s = node.step;
  return (
    <div
      style={{
        border: `1px solid ${stepTone(s.status).border}`,
        borderRadius: 6,
        padding: '6px 8px',
        display: 'flex',
        alignItems: 'center',
        gap: 6,
        fontSize: 12,
      }}
    >
      <StatusDot node={node} />
      <span
        style={{
          fontWeight: 600,
          overflow: 'hidden',
          textOverflow: 'ellipsis',
          whiteSpace: 'nowrap',
          flex: 1,
          minWidth: 0,
        }}
      >
        {shortName(s.agent_slug) || s.step_type}
      </span>
      {node.confidence && (
        <span style={{ color: '#8c8c8c', flexShrink: 0, whiteSpace: 'nowrap' }}>conf={node.confidence}</span>
      )}
      {s.error && <span style={{ color: '#ff4d4f', flexShrink: 0 }}>✘</span>}
    </div>
  );
}

export function SpecialistGroup(props: { title: string; steps: StepNodeVM[]; observations: StepNodeVM['observations'] }) {
  const { title, steps, observations } = props;
  const reporters = steps.filter((n) => n.step.report);

  const collapseItems: { key: string; label: string; children: React.ReactNode }[] = [];
  if (observations.length > 0) {
    collapseItems.push({
      key: 'obs',
      label: `执行过程（${observations.length}）`,
      children: <ObservationFeed items={observations} />,
    });
  }
  if (reporters.length > 0) {
    collapseItems.push({
      key: 'reports',
      label: `专家报告（${reporters.length}）`,
      children: (
        <Space direction="vertical" size={10} style={{ width: '100%' }}>
          {reporters.map((n) => (
            <div key={n.step.id}>
              <Typography.Text strong style={{ fontSize: 12 }}>
                {shortName(n.step.agent_slug) || n.step.step_type}
              </Typography.Text>
              <PlanReportView raw={n.step.report!} />
            </div>
          ))}
        </Space>
      ),
    });
  }

  return (
    <Card size="small" title={`${title}（并行 ${steps.length} 路）`}>
      <Space direction="vertical" size={8} style={{ width: '100%' }}>
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(220px, 1fr))', gap: 8 }}>
          {steps.map((n, i) => (
            <StepCell key={`${n.step.id}-${n.step.agent_slug}-${i}`} node={n} />
          ))}
        </div>
        {collapseItems.length > 0 && <Collapse size="small" items={collapseItems} />}
      </Space>
    </Card>
  );
}
