// 运行轨迹 · 会话指标条（批次四百五十五，spec §5.3）。
//
// ⭐ 口径**单源**：全部指标由 trajectoryModel.aggregateMetrics 一处算出，
// 本组件只格式化展示（不在组件里另算一遍——两处算就会对不上数）。
import type { TrajectoryMetrics } from '../../../runtime/projections/trajectoryModel';
import { formatSpan } from '../../../runtime/projections/trajectoryModel';

export function TrajectoryMetricsBar({ metrics }: { metrics: TrajectoryMetrics }) {
  const chips: { key: string; label: string; value: string; tone?: 'error' | 'warn' }[] = [
    { key: 'rounds', label: '轮次', value: String(metrics.rounds) },
    { key: 'steps', label: '环节', value: String(metrics.steps) },
    { key: 'tools', label: '工具调用', value: String(metrics.toolCalls) },
    {
      key: 'approvals',
      label: '审批',
      value: `${metrics.approvals}${metrics.approvalsRejected > 0 ? `（拒 ${metrics.approvalsRejected}）` : ''}`,
      tone: metrics.approvalsRejected > 0 ? 'warn' : undefined,
    },
    { key: 'errors', label: '失败', value: String(metrics.errors), tone: metrics.errors > 0 ? 'error' : undefined },
    { key: 'span', label: '跨度', value: formatSpan(metrics.spanMs) },
  ];
  return (
    <div className="traj-metrics">
      {chips.map((c) => (
        <span key={c.key} className={`traj-metric${c.tone ? ` is-${c.tone}` : ''}`}>
          <span className="traj-metric-label">{c.label}</span>
          <span className="traj-metric-value mono">{c.value}</span>
        </span>
      ))}
    </div>
  );
}
