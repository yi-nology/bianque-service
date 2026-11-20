// 并行专家组：depth 相同的连续子步骤折叠为网格卡片——"多专家会诊"的核心观感。
// 网格下方为组级用量/耗时汇总 + 各专家独立的轮次观测流（合并流按 agent 切分——
// 并行专家的 iteration 序列相互独立，先切分再分组才不会串轮）+ 各成员报告。
import { Card, Collapse, Space, Typography } from 'antd';
import { useMemo } from 'react';
import { useRunningPanels } from './useRunningPanels';
import { stepTone } from '../../theme';
import type { StepNodeVM, UsageDigest } from '../../types/domain';
import { PlanReportView } from './PlanReportView';
import { RoundFeed } from './ObservationFeed';
import { groupByAgent } from '../../runtime/projections/observationRounds';
import { UsageMuted } from '../shared/UsageMuted';
import { useExpertNames } from '../../hooks/useExpertNames';
import { envelopeDurationText } from '../../utils/datetime';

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
  const agentName = useExpertNames();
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
        {s.agent_slug ? agentName(s.agent_slug) : s.step_type}
      </span>
      {node.confidence && (
        <span style={{ color: 'var(--text-secondary)', flexShrink: 0, whiteSpace: 'nowrap' }}>
          置信 {node.confidence}
        </span>
      )}
      {s.error && <span style={{ color: '#ff4d4f', flexShrink: 0 }}>✘</span>}
    </div>
  );
}

// 组级用量汇总：成员节点 digest 求和（组观测流的事件 usage 不重复计——llm_usage 挂在各成员 step 上）。
function sumUsage(steps: StepNodeVM[]): UsageDigest | undefined {
  let total: UsageDigest | undefined;
  for (const n of steps) {
    if (!n.usage) continue;
    total = {
      prompt: (total?.prompt ?? 0) + n.usage.prompt,
      completion: (total?.completion ?? 0) + n.usage.completion,
      calls: (total?.calls ?? 0) + n.usage.calls,
      cached: (total?.cached ?? 0) + (n.usage.cached ?? 0),
      costUsd: (total?.costUsd ?? 0) + (n.usage.costUsd ?? 0),
    };
  }
  return total;
}

export function SpecialistGroup(props: { title: string; steps: StepNodeVM[]; observations: StepNodeVM['observations'] }) {
  const { title, steps, observations } = props;
  const agentName = useExpertNames();
  const anyRunning = steps.some((n) => n.step.status === 'running' || n.step.status === 'created');
  const reporters = steps.filter((n) => n.step.report);
  const usage = useMemo(() => sumUsage(steps), [steps]);
  const duration = useMemo(() => envelopeDurationText(steps), [steps]);
  // 并行专家组同样「运行中思考可见」（批次六百一十九）：任一路在跑就展开执行过程，
  // 全部进入终态后自动收起（用户手动开合优先）。
  const panels = useRunningPanels(anyRunning);

  // 合并流按 agent 切分（保序），各专家独立走轮次视图；roundUsage 从成员节点取（同一 slug）。
  const perAgent = useMemo(() => groupByAgent(observations), [observations]);
  const roundUsageByAgent = useMemo(() => {
    const m = new Map<string, StepNodeVM['roundUsage']>();
    for (const n of steps) m.set(n.step.agent_slug, n.roundUsage);
    return m;
  }, [steps]);

  const collapseItems: { key: string; label: string; children: React.ReactNode }[] = [];
  if (observations.length > 0) {
    collapseItems.push({
      key: 'obs',
      label: `执行过程（${observations.length}）`,
      children: (
        <Space direction="vertical" size={10} style={{ width: '100%' }}>
          {perAgent.map(({ agent, items }) => (
            <div key={agent}>
              <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                {agent ? agentName(agent) : agent} · {items.length} 条
              </Typography.Text>
              <RoundFeed items={items} roundUsage={roundUsageByAgent.get(agent)} />
            </div>
          ))}
        </Space>
      ),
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
                {n.step.agent_slug ? agentName(n.step.agent_slug) : n.step.step_type}
              </Typography.Text>
              <PlanReportView raw={n.step.report!} />
            </div>
          ))}
        </Space>
      ),
    });
  }

  return (
    <Card size="small" title={`${title}（并行 ${steps.length} 路）`} className={anyRunning ? "step-running" : undefined}>
      <Space direction="vertical" size={8} style={{ width: '100%' }}>
        <Space wrap size={6}>
          {duration && (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              耗时 {duration}
            </Typography.Text>
          )}
          {usage && <UsageMuted usage={usage} />}
        </Space>
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(220px, 1fr))', gap: 8 }}>
          {steps.map((n, i) => (
            <StepCell key={`${n.step.id}-${n.step.agent_slug}-${i}`} node={n} />
          ))}
        </div>
        {collapseItems.length > 0 && (
          <Collapse size="small" items={collapseItems} activeKey={panels.activeKey} onChange={panels.onChange} />
        )}
      </Space>
    </Card>
  );
}
