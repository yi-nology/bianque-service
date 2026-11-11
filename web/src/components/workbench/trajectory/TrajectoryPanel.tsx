// 运行轨迹面板正文（批次四百六十，从 tabs/TrajectoryTab.tsx 迁出）。
//
// ⭐ 迁出原因：轨迹从「停靠面板里的一个 tab」升级为「独立宽抽屉」⇒ 正文
// （指标条 / 泳道时间轴 / 账本 | 检视分栏）需要脱离 tab 栏的窄栏语境。
// 本文件只管**正文**，容器（Drawer / tab 栏）由调用方决定——
// 这正是 octop 的 `TrajectoryDrawer` 做的事（正文四件套与容器解耦）。
//
// ⭐ 与对话流**同源**：数据源是 sessionStore.events（左侧时间线消费的**同一份**
// 事件），**不自建流**。若另开一条流会出现「对话里已见工具调用、轨迹里还没有」
// 的双源不一致——那是最难查的一类不一致（两个视图都在动，但内容对不上）。
import { useMemo, useState } from 'react';
import { useSessionStore } from '../../../store/sessionStore';
import { TrajectoryTimeline } from './TrajectoryTimeline';
import { TrajectoryLedger } from './TrajectoryLedger';
import { TrajectoryInspector } from './TrajectoryInspector';
import { TrajectoryMetricsBar } from './TrajectoryMetricsBar';
import { aggregateMetrics, buildTrajectoryRows } from '../../../runtime/projections/trajectoryModel';

export function TrajectoryPanel({ sessionId }: { sessionId: string }) {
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
