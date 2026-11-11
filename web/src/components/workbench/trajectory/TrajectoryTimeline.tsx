// 运行轨迹 · 泳道时间轴（批次四百五十五，spec §5.3）。
//
// ⭐ **真时间轴**：横轴是事件**实测时刻**（occurred_at），span 宽度是**实测耗时**
// （tool_result 的 latency_ms / step_finished 的 latency_ms）——**没有实测耗时
// 就不画宽度**（渲染成一个点），**绝不按 payload 体积估算时长**
// （octop 的 duration 模式是这么做的，时长是编的，不可当性能数据）。
import { useMemo } from 'react';
import type { TrajectoryRow } from '../../../runtime/projections/trajectoryModel';
import { formatSpan, laneForKind } from '../../../runtime/projections/trajectoryModel';

const LANE_LABELS = ['输入 / 系统', '模型 / 环节', '工具 / 审批 / 链'];

export interface TrajectoryTimelineProps {
  rows: TrajectoryRow[];
  selectedId: string | null;
  onSelect: (id: string) => void;
}

interface Span {
  row: TrajectoryRow;
  leftPct: number;
  widthPct: number;
}

export function TrajectoryTimeline({ rows, selectedId, onSelect }: TrajectoryTimelineProps) {
  const { spans, domain, ticks } = useMemo(() => {
    const timed = rows.filter((r) => r.occurredAt > 0);
    if (timed.length === 0) return { spans: [] as Span[], domain: null as null | [number, number], ticks: [] as number[] };
    const min = Math.min(...timed.map((r) => r.occurredAt));
    const max = Math.max(...timed.map((r) => r.occurredAt + (r.durationMs ?? 0)));
    // 退化域：所有事件同一毫秒 ⇒ 给一个 1s 的窗口，否则除零。
    const lo = min;
    const hi = max > min ? max : min + 1000;
    const width = hi - lo;
    const out: Span[] = timed.map((row) => {
      const left = ((row.occurredAt - lo) / width) * 100;
      const dur = row.durationMs ?? 0;
      const widthPct = dur > 0 ? Math.max((dur / width) * 100, 0.4) : 0;
      return { row, leftPct: Math.min(Math.max(left, 0), 100), widthPct };
    });
    // 刻度：4 等分（实测时间，非等距猜测）。
    const t: number[] = [];
    for (let i = 0; i <= 4; i += 1) t.push(lo + (width * i) / 4);
    return { spans: out, domain: [lo, hi] as [number, number], ticks: t };
  }, [rows]);

  if (spans.length === 0) {
    return (
      <div className="traj-timeline traj-timeline-empty">
        <span className="mono">暂无带时刻的事件</span>
      </div>
    );
  }

  return (
    <div className="traj-timeline" role="img" aria-label="运行轨迹时间轴">
      <div className="traj-timeline-ruler">
        {ticks.map((t, i) => (
          <span key={i} className="traj-timeline-tick mono" style={{ left: `${(i / 4) * 100}%` }}>
            {new Date(t).toLocaleTimeString('zh-CN', { hour12: false })}
          </span>
        ))}
      </div>
      <div className="traj-timeline-lanes">
        {LANE_LABELS.map((label, lane) => (
          <div key={label} className="traj-timeline-lane">
            <span className="traj-timeline-lane-label">{label}</span>
            <div className="traj-timeline-lane-track">
              {spans
                .filter((s) => laneForKind(s.row.kind) === lane)
                .map((s) => (
                  <button
                    key={s.row.id}
                    type="button"
                    className={`traj-span traj-kind-${s.row.kind}${s.row.isError ? ' is-error' : ''}${
                      selectedId === s.row.id ? ' is-selected' : ''
                    }`}
                    style={{ left: `${s.leftPct}%`, width: `${s.widthPct}%` }}
                    onClick={() => onSelect(s.row.id)}
                    title={`${s.row.title}${s.row.durationMs ? ` · ${formatSpan(s.row.durationMs)}` : ''}`}
                    aria-label={s.row.title}
                  />
                ))}
            </div>
          </div>
        ))}
      </div>
      {domain ? (
        <div className="traj-timeline-foot mono">
          起点 {new Date(domain[0]).toLocaleTimeString('zh-CN', { hour12: false })} ·{' '}
          {formatSpan(domain[1] - domain[0])} 跨度
        </div>
      ) : null}
    </div>
  );
}
