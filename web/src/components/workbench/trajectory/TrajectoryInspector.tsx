// 运行轨迹 · 单事件检视（批次四百五十五，spec §5.3）。
//
// payload 默认折叠——事件载荷常有整段工具输出，全展开会把检视面撑爆，
// 且真正的结论字段（工具名/耗时/裁决）在标题区已经可见。
import { useState } from 'react';
import type { TrajectoryRow } from '../../../runtime/projections/trajectoryModel';
import { formatSpan } from '../../../runtime/projections/trajectoryModel';

const KIND_LABEL: Record<TrajectoryRow['kind'], string> = {
  user: '输入',
  assistant: '模型',
  tool: '工具',
  step: '环节',
  approval: '审批',
  chain: '链',
  system: '系统',
};

/** 事件级别的人话（批次四百七十二）：此前直显英文枚举（info/warn/error/debug）。 */
const LEVEL_LABEL: Record<string, string> = {
  info: '信息',
  debug: '调试',
  warn: '警告',
  warning: '警告',
  error: '错误',
  fatal: '致命',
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
        {/* ⚠️ 人话化（批次四百七十二）：此前直接显 `row.level` ⇒ 英文枚举
            （info/warn/error/debug）怼到运维脸上 ⇒ 翻成中文。 */}
        <dd>{LEVEL_LABEL[row.level] ?? row.level}</dd>
        <dt>事件</dt>
        {/* ⚠️ 内部事件 ID 对运维无用但排障必需 ⇒ **默认折叠**成「1 条 / N 条合成」，
            展开才见 ID（可复制去查日志）。
            此前单条时直接显裸 ID ⇒ 「事件 51」看着像随机数（实弹）。 */}
        <dd>
          <details className="traj-inspector-ids">
            <summary>{row.eventIds.length > 1 ? `${row.eventIds.length} 条合成（展开看 ID）` : '1 条（展开看 ID）'}</summary>
            <div className="traj-inspector-id-list mono">{row.eventIds.join(', ') || '—'}</div>
          </details>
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
