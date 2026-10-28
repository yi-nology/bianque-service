// 运行轨迹 · 单事件检视（批次四百五十五，spec §5.3）。
//
// payload 默认折叠——事件载荷常有整段工具输出，全展开会把检视面撑爆，
// 且真正的结论字段（工具名/耗时/裁决）在标题区已经可见。
import { useState } from 'react';
import type { TrajectoryRow } from './trajectoryModel';
import { formatSpan } from './trajectoryModel';

const KIND_LABEL: Record<TrajectoryRow['kind'], string> = {
  user: '输入',
  assistant: '模型',
  tool: '工具',
  step: '环节',
  approval: '审批',
  chain: '链',
  system: '系统',
};

export function TrajectoryInspector({ row }: { row: TrajectoryRow | null }) {
  const [showPayload, setShowPayload] = useState(false);
  if (!row) {
    return (
      <div className="traj-inspector traj-inspector-empty mono">选中一条事件查看详情</div>
    );
  }
  return (
    <div className="traj-inspector">
      <div className="traj-inspector-head">
        <span className={`traj-kind-badge traj-kind-${row.kind}`}>{KIND_LABEL[row.kind]}</span>
        <span className="traj-inspector-title">{row.title}</span>
      </div>
      <dl className="traj-inspector-facts mono">
        <dt>时刻</dt>
        <dd>{row.occurredAt > 0 ? new Date(row.occurredAt).toLocaleString('zh-CN', { hour12: false }) : '—'}</dd>
        <dt>耗时</dt>
        <dd>{row.durationMs ? formatSpan(row.durationMs) : '—（无实测）'}</dd>
        {row.agent ? (
          <>
            <dt>执行者</dt>
            <dd>{row.agent}</dd>
          </>
        ) : null}
        {row.tool ? (
          <>
            <dt>工具</dt>
            <dd>{row.tool}</dd>
          </>
        ) : null}
        <dt>级别</dt>
        <dd>{row.level}</dd>
        <dt>事件</dt>
        <dd>
          {row.eventIds.length > 1
            ? `${row.eventIds.length} 条合成（${row.eventIds.join(', ')}）`
            : String(row.eventIds[0] ?? '—')}
        </dd>
      </dl>
      {row.detail ? (
        <div className="traj-inspector-detail">
          <div className="traj-inspector-label">明细</div>
          <pre className="traj-inspector-pre mono">{row.detail}</pre>
        </div>
      ) : null}
      {row.payload ? (
        <div className="traj-inspector-payload">
          <button
            type="button"
            className="traj-inspector-toggle"
            onClick={() => setShowPayload((v) => !v)}
            aria-expanded={showPayload}
          >
            {showPayload ? '收起载荷' : '展开载荷'}
          </button>
          {showPayload ? (
            <pre className="traj-inspector-pre mono">{JSON.stringify(row.payload, null, 2)}</pre>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
