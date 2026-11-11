// 运行轨迹 · 事件账本（批次四百五十五，spec §5.3）。
//
// ⭐ **虚拟滚动**：长会话事件动辄数千条（LLM delta 逐条落库），全量渲染会拖垮
// 面板——octop 的账本正是**零虚拟化 + 每帧全量重算**（其性能热点，本批不抄）。
import { useEffect, useRef, useState } from 'react';
import type { TrajectoryRow } from '../../../runtime/projections/trajectoryModel';
import { formatSpan } from '../../../runtime/projections/trajectoryModel';

const ROW_HEIGHT = 28;
/** 视口外额外渲染的行数（overscan）。 */
const OVERSCAN = 8;

const KIND_LABEL: Record<TrajectoryRow['kind'], string> = {
  user: '输入',
  assistant: '模型',
  tool: '工具',
  step: '环节',
  approval: '审批',
  chain: '链',
  system: '系统',
};

export interface TrajectoryLedgerProps {
  rows: TrajectoryRow[];
  selectedId: string | null;
  onSelect: (id: string) => void;
}

export function TrajectoryLedger({ rows, selectedId, onSelect }: TrajectoryLedgerProps) {
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const [scrollTop, setScrollTop] = useState(0);
  const [viewportH, setViewportH] = useState(240);

  useEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    const measure = () => setViewportH(el.clientHeight || 240);
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const total = rows.length;
  const start = Math.max(0, Math.floor(scrollTop / ROW_HEIGHT) - OVERSCAN);
  const end = Math.min(total, Math.ceil((scrollTop + viewportH) / ROW_HEIGHT) + OVERSCAN);
  const visible = rows.slice(start, end);

  return (
    <div className="traj-ledger" ref={scrollRef} onScroll={(e) => setScrollTop(e.currentTarget.scrollTop)}>
      <div className="traj-ledger-head">
        <span className="traj-col-time">时刻</span>
        <span className="traj-col-kind">类</span>
        <span className="traj-col-title">事件</span>
        <span className="traj-col-dur">耗时</span>
      </div>
      <div className="traj-ledger-body" style={{ height: total * ROW_HEIGHT }}>
        <div style={{ transform: `translateY(${start * ROW_HEIGHT}px)` }}>
          {visible.map((row) => (
            <button
              key={row.id}
              type="button"
              className={`traj-ledger-row${selectedId === row.id ? ' is-selected' : ''}${row.isError ? ' is-error' : ''}`}
              style={{ height: ROW_HEIGHT }}
              onClick={() => onSelect(row.id)}
              title={row.detail ?? row.title}
            >
              <span className="traj-col-time mono">
                {row.occurredAt > 0
                  ? new Date(row.occurredAt).toLocaleTimeString('zh-CN', { hour12: false })
                  : '—'}
              </span>
              <span className={`traj-col-kind traj-kind-${row.kind}`}>{KIND_LABEL[row.kind]}</span>
              <span className="traj-col-title">{row.title}</span>
              <span className="traj-col-dur mono">{row.durationMs ? formatSpan(row.durationMs) : '—'}</span>
            </button>
          ))}
        </div>
      </div>
      {total === 0 && <div className="traj-ledger-empty mono">暂无事件</div>}
    </div>
  );
}
