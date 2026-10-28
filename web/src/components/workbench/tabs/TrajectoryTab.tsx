// 运行轨迹面板（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §5）。
//
// ⭐ 与对话流**同源**：数据源是 sessionStore.events（左侧时间线消费的**同一份**
// 事件），**不自建流**。若另开一条流会出现「对话里已见工具调用、轨迹里还没有」
// 的双源不一致——那是最难查的一类不一致（两个视图都在动，但内容对不上）。
import { useMemo, useState } from 'react';
import { useSessionStore } from '../../../store/sessionStore';
import { TrajectoryTimeline } from '../trajectory/TrajectoryTimeline';
import { TrajectoryLedger } from '../trajectory/TrajectoryLedger';
import { TrajectoryInspector } from '../trajectory/TrajectoryInspector';
import { TrajectoryMetricsBar } from '../trajectory/TrajectoryMetricsBar';
import { aggregateMetrics, buildTrajectoryRows } from '../trajectory/trajectoryModel';

export function TrajectoryTab({ sessionId }: { sessionId: string }) {
  const events = useSessionStore((s) => s.events);
  const [selectedId, setSelectedId] = useState<string | null>(null);

  const rows = useMemo(() => buildTrajectoryRows(events), [events]);
  const metrics = useMemo(() => aggregateMetrics(rows), [rows]);
  const selected = useMemo(
    () => rows.find((r) => r.id === selectedId) ?? null,
    [rows, selectedId],
  );

  if (!sessionId) {
    return (
      <div className="traj-empty mono">未选择会话——轨迹按会话维度组织。</div>
    );
  }

  if (rows.length === 0) {
    return (
      <div className="traj-empty mono">
        尚无事件。会话开始执行后，事件流会实时进入这里。
      </div>
    );
  }

  return (
    <div className="traj">
      <TrajectoryMetricsBar metrics={metrics} />
      <TrajectoryTimeline rows={rows} selectedId={selectedId} onSelect={setSelectedId} />
      <div className="traj-split">
        <TrajectoryLedger rows={rows} selectedId={selectedId} onSelect={setSelectedId} />
        <TrajectoryInspector row={selected} />
      </div>
    </div>
  );
}
