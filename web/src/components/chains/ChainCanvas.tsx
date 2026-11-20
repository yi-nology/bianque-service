// 链画布只读渲染层（编辑器与会话页运行时拓扑共用）：视图变换（平移/缩放/适应）、
// 边几何（含 bypass 侧弧与箭头）、节点/列头/端点渲染、运行态叠加（states）。
// 结构编辑与属性面板归 ChainDagEditor；这里不持有业务状态，states 由调用方折叠注入。
//
// 两套模型共用一张画布：v2 树模型（buildChainGraph）与 v3 图模型（buildGraphDag）——
// 分派口径 = 顶层 version ≥ 3（isGraphSpec），与后端解析分派一致。
import { forwardRef, useEffect, useImperativeHandle, useMemo, useRef, useState } from 'react';
import { buildChainGraph, buildGraphDag, chainTypeMeta, edgeCurve, isGraphSpec } from '../../utils/chainGraph';
import type { ChainSpecVM, DagEdgeVM, DagNodeVM } from '../../utils/chainGraph';
import type { ChainNodeRunState } from '../../utils/chainRuntime';

export interface ChainCanvasHandle {
  fit(): void;
  zoom(factor: number): void;
}

export interface ChainCanvasProps {
  spec: ChainSpecVM;
  expertNames?: Record<string, string>;
  problems?: string[];
  states?: Record<string, ChainNodeRunState>;
  selected?: string | null;
  onSelect?: (path: string | null) => void;
  /** 图模型：选中边（边 id = e{下标}）；给了 onSelectEdge 画布上的边即可点选。 */
  selectedEdge?: string | null;
  onSelectEdge?: (edgeId: string | null) => void;
  /** 图模型：连线模式下的源节点 id（画布上高亮提示「下一步点目标节点」）。 */
  connecting?: string | null;
  /** 图模型：多选（框选）中的节点 id 集合——画布上高亮显示。 */
  multiSelected?: string[];
  /** 图模型：Shift+拖拽框选回调（给 ids = 命中的节点 id 集合）。 */
  onBoxSelect?: (ids: string[]) => void;
  /** 图模型编辑态：节点底部渲染连线手柄，按住拖到目标节点=连线（批620）。 */
  connectable?: boolean;
  onConnectDragStart?: (fromId: string) => void;
  /** 松手时命中节点=目标 id；落在空白/自身=null（调用方取消连线）。 */
  onConnectDragEnd?: (toId: string | null) => void;
  fitKey?: string | number; // 变化时重新自动适应画布（打开/切换链）
  emptyHint?: string;
}

interface View {
  x: number;
  y: number;
  k: number;
}

const K_MIN = 0.35;
const K_MAX = 1.6;

function clamp(v: number, lo: number, hi: number): number {
  return Math.min(hi, Math.max(lo, v));
}

// nodeAtPoint 命中测试（纯，批620 拖拽连线）：点落在哪个**可编辑**节点矩形内
// （端点胶囊/分支列头不是可编辑节点，不参与——与框选同一判据）。
export function nodeAtPoint(nodes: DagNodeVM[], p: { x: number; y: number }): string | null {
  for (const n of nodes) {
    if (n.kind === 'start' || n.kind === 'end' || n.kind === 'branch-label') continue;
    if (p.x >= n.x && p.x <= n.x + n.w && p.y >= n.y && p.y <= n.y + n.h) return n.id;
  }
  return null;
}

// 边类着色（与 chainGraph CHAIN_TYPE_META 同源语义；join 中性色固定，与箭头 marker 一致）。
const DAG_EDGE_COLORS: Record<string, string> = {
  flow: 'var(--fn-color-brand)',
  then: '#3fb950',
  else: '#faad14',
  bypass: '#faad14',
  branch: '#f759ab',
  join: '#8c8c8c',
};

// 运行态视觉：右上角状态点（颜色）+ 节点类名（边框/脉动/降透明）。
// 导出供拓扑抽屉迷你轨道灯同源取色。
export const RUN_STATE_VISUAL: Record<string, { color: string; label: string }> = {
  running: { color: 'var(--fn-color-brand)', label: '执行中' },
  succeeded: { color: '#3fb950', label: '成功' },
  approved: { color: '#3fb950', label: '已批准' },
  failed: { color: '#ff4d4f', label: '失败' },
  rejected: { color: '#ff4d4f', label: '已驳回' },
  expired: { color: '#ff4d4f', label: '已超时' },
  blocked: { color: '#faad14', label: '被拦降级' },
  waiting: { color: '#9254de', label: '等待审批' },
  skipped: { color: '#8c8c8c', label: '未执行' },
};

function zoomAt(v: View, mx: number, my: number, factor: number): View {
  const k = clamp(v.k * factor, K_MIN, K_MAX);
  const r = k / v.k;
  return { k, x: mx - (mx - v.x) * r, y: my - (my - v.y) * r };
}

export const ChainCanvas = forwardRef<ChainCanvasHandle, ChainCanvasProps>(function ChainCanvas(
  { spec, expertNames, problems, states, selected, onSelect, selectedEdge, onSelectEdge, connecting, multiSelected, onBoxSelect, connectable, onConnectDragStart, onConnectDragEnd, fitKey, emptyHint },
  ref,
) {
  const [view, setView] = useState<View>({ x: 40, y: 24, k: 1 });
  const containerRef = useRef<HTMLDivElement | null>(null);
  const panRef = useRef<{ sx: number; sy: number; vx: number; vy: number } | null>(null);
  // 框选矩形（画布坐标）：起点 + 当前位置。
  const [box, setBox] = useState<{ x0: number; y0: number; x1: number; y1: number } | null>(null);
  const boxRef = useRef<{ x0: number; y0: number } | null>(null);
  // 拖拽连线（批620）：从节点底部手柄拖出，幽灵虚线跟手，松手命中节点=目标。
  const [dragConnect, setDragConnect] = useState<{ from: string; x1: number; y1: number; x2: number; y2: number } | null>(null);
  const dragRef = useRef<{ from: string } | null>(null);
  // 视图变换的 ref 镜像：window 级事件回调读现状（不随渲染重建闭包）。
  const viewRef = useRef<View>(view);
  viewRef.current = view;

  const graphMode = isGraphSpec(spec);
  const graph = useMemo(
    () =>
      graphMode
        ? buildGraphDag(spec.nodes ?? [], spec.edges ?? [], { expertNames, problems })
        : buildChainGraph(spec, { expertNames, problems }),
    [graphMode, spec, expertNames, problems],
  );
  const byId = useMemo(() => Object.fromEntries(graph.nodes.map((n) => [n.id, n])), [graph]);
  const multiSet = useMemo(() => new Set(multiSelected ?? []), [multiSelected]);
  // 节点几何的 ref 镜像：window 级 mouseup 回调只注册一次，必须读**当前**布局，
  // 否则框选命中的是首帧的节点位置（编辑后框选会选错/选空）。
  const nodesRef = useRef(graph.nodes);
  nodesRef.current = graph.nodes;

  const fit = (): void => {
    const el = containerRef.current;
    if (!el) return;
    const k = clamp(Math.min(el.clientWidth / (graph.width + 40), el.clientHeight / (graph.height + 40), 1.2), K_MIN, K_MAX);
    setView({ k, x: (el.clientWidth - graph.width * k) / 2, y: 16 });
  };

  useImperativeHandle(ref, () => ({
    fit,
    zoom: (factor: number): void => setView((v) => zoomAt(v, 0, 0, factor)),
  }));

  // 滚轮缩放（原生绑定以 preventDefault，防外层容器滚动）
  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;
    const onWheel = (e: WheelEvent): void => {
      e.preventDefault();
      const rect = el.getBoundingClientRect();
      setView((v) => zoomAt(v, e.clientX - rect.left, e.clientY - rect.top, e.deltaY < 0 ? 1.12 : 1 / 1.12));
    };
    el.addEventListener('wheel', onWheel, { passive: false });
    return () => el.removeEventListener('wheel', onWheel);
  }, []);

  useEffect(() => {
    const onMove = (e: MouseEvent): void => {
      if (panRef.current) {
        setView((v) => ({
          ...v,
          x: panRef.current!.vx + e.clientX - panRef.current!.sx,
          y: panRef.current!.vy + e.clientY - panRef.current!.sy,
        }));
        return;
      }
      if (boxRef.current) {
        const p = toGraphPoint(e.clientX, e.clientY);
        setBox({ x0: boxRef.current.x0, y0: boxRef.current.y0, x1: p.x, y1: p.y });
        return;
      }
      if (dragRef.current) {
        const p = toGraphPoint(e.clientX, e.clientY);
        setDragConnect((prev) => (prev ? { ...prev, x2: p.x, y2: p.y } : prev));
      }
    };
    const onUp = (e: MouseEvent): void => {
      panRef.current = null;
      if (dragRef.current) {
        // 拖拽连线收尾：命中可编辑节点=目标；空白/自身=null（调用方取消）。
        dragRef.current = null;
        setDragConnect(null);
        const p = toGraphPoint(e.clientX, e.clientY);
        const hit = nodeAtPoint(nodesRef.current, p);
        onConnectDragEnd?.(hit);
        return;
      }
      const start = boxRef.current;
      if (!start) return;
      boxRef.current = null;
      const p = toGraphPoint(e.clientX, e.clientY);
      const rect = { x0: start.x0, y0: start.y0, x1: p.x, y1: p.y };
      setBox(null);
      onBoxSelect?.(nodesInBox(rect));
    };
    window.addEventListener('mousemove', onMove);
    window.addEventListener('mouseup', onUp);
    return () => {
      window.removeEventListener('mousemove', onMove);
      window.removeEventListener('mouseup', onUp);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // fitKey 变化（打开/切换链）后自动适应；等容器完成布局再量尺寸
  useEffect(() => {
    if (fitKey === undefined) return;
    const t = setTimeout(fit, 80);
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [fitKey]);

  // ── 边渲染几何（svg 与节点同处变换容器内，直接用图坐标）──
  // 长边走「中点偏移」曲线（edgeCurve）：横穿两列时弓出绕开中间节点行。
  const edgePath = (e: DagEdgeVM): string => {
    const a = byId[e.from];
    const b = byId[e.to];
    if (!a || !b) return '';
    const x1 = a.x + a.w / 2;
    const y1 = a.y + a.h;
    const x2 = b.x + b.w / 2;
    const y2 = b.y;
    if (e.cls === 'bypass' && e.bend) {
      const bx = (x1 + x2) / 2 + e.bend;
      const my = (y1 + y2) / 2;
      return `M ${x1} ${y1} Q ${bx} ${my}, ${x2} ${y2}`;
    }
    return edgeCurve(x1, y1, x2, y2).d;
  };
  const edgeMid = (e: DagEdgeVM): { x: number; y: number } | null => {
    const a = byId[e.from];
    const b = byId[e.to];
    if (!a || !b) return null;
    if (e.cls === 'bypass' && e.bend) {
      // 二次贝塞尔 t=0.5 点：0.25·P0 + 0.5·P1 + 0.25·P2
      return { x: (a.x + a.w / 2 + b.x + b.w / 2) / 2 + e.bend / 2, y: (a.y + a.h + b.y) / 2 };
    }
    return edgeCurve(a.x + a.w / 2, a.y + a.h, b.x + b.w / 2, b.y).mid;
  };

  // ── 框选（Shift+拖拽）：屏幕坐标 → 画布坐标 ──
  const toGraphPoint = (clientX: number, clientY: number): { x: number; y: number } => {
    const el = containerRef.current;
    if (!el) return { x: 0, y: 0 };
    const rect = el.getBoundingClientRect();
    const v = viewRef.current;
    return { x: (clientX - rect.left - v.x) / v.k, y: (clientY - rect.top - v.y) / v.k };
  };

  // 落在框内的节点（**整块**在框内才算选中；端点胶囊/分支列头不是可编辑节点，不参与）。
  const nodesInBox = (rect: { x0: number; y0: number; x1: number; y1: number }): string[] => {
    const minX = Math.min(rect.x0, rect.x1);
    const maxX = Math.max(rect.x0, rect.x1);
    const minY = Math.min(rect.y0, rect.y1);
    const maxY = Math.max(rect.y0, rect.y1);
    return nodesRef.current
      .filter((n) => n.kind !== 'start' && n.kind !== 'end' && n.kind !== 'branch-label')
      .filter((n) => n.x >= minX && n.x + n.w <= maxX && n.y >= minY && n.y + n.h <= maxY)
      .map((n) => n.id);
  };

  return (
    <div
      ref={containerRef}
      className="dag-canvas"
      onMouseDown={(e) => {
        if (e.target !== e.currentTarget) return;
        // Shift+拖拽 = 框选（多选）；普通拖拽 = 平移画布。
        if (e.shiftKey && onBoxSelect) {
          const p = toGraphPoint(e.clientX, e.clientY);
          boxRef.current = { x0: p.x, y0: p.y };
          setBox({ x0: p.x, y0: p.y, x1: p.x, y1: p.y });
          return;
        }
        panRef.current = { sx: e.clientX, sy: e.clientY, vx: view.x, vy: view.y };
        onSelect?.(null);
      }}
    >
      <div style={{ position: 'absolute', inset: 0, transformOrigin: '0 0', transform: `translate(${view.x}px, ${view.y}px) scale(${view.k})` }}>
        <svg width={graph.width} height={graph.height} style={{ position: 'absolute', left: 0, top: 0, pointerEvents: 'none' }}>
          <defs>
            {Object.entries(DAG_EDGE_COLORS).map(([cls, color]) => (
              <marker key={cls} id={`dag-arrow-${cls}`} viewBox="0 0 8 8" refX="7" refY="4" markerWidth="6.5" markerHeight="6.5" orient="auto-start-reverse">
                <path d="M0,0 L8,4 L0,8 z" fill={color} />
              </marker>
            ))}
          </defs>
          {graph.edges.map((e, i) => {
            const d = edgePath(e);
            if (!d) return null;
            const mid = edgeMid(e);
            const edgeId = e.id ?? `e${i}`;
            const isSel = selectedEdge === edgeId;
            // ⭐ 命中边高亮（批次四百二十一）：v3 的分支表达在**边上**（edge.port），
            // condition 节点命中哪个 case ⇒ 哪条出边被激活。此前画布只显示「节点绿了」，
            // **看不出走了哪条边** ⇒ v3 最有辨识度的能力在运行态不可见。
            // 判据：边的 (from, port) 命中某个 condition 节点的 states[].branch。
            const isHit = e.port
              ? Object.entries(states ?? {}).some(
                  ([nid, st]) => nid === e.from && st.branch === e.port,
                )
              : false;
            // 边状态用内联样式覆盖（CSS 类定常态色）：校验命中=红、选中=紫、**运行命中=绿**。
            // 不改 styles.css——那是并发会话的在途文件。
            const stroke = e.invalid ? '#ff4d4f' : isSel ? '#9254de' : isHit ? '#52c41a' : undefined;
            return (
              <g
                key={i}
                className={`dag-edge dag-edge--${e.cls}`}
                style={onSelectEdge ? { pointerEvents: 'auto', cursor: 'pointer' } : undefined}
                onClick={
                  onSelectEdge
                    ? (ev) => {
                        ev.stopPropagation();
                        onSelectEdge(isSel ? null : edgeId);
                      }
                    : undefined
                }
              >
                <path d={d} markerEnd={`url(#dag-arrow-${e.cls})`} style={stroke ? { stroke, strokeWidth: 2.4 } : undefined} />
                {e.label && mid && (
                  <text x={mid.x} y={mid.y} textAnchor="middle">
                    {e.label}
                  </text>
                )}
              </g>
            );
          })}
          {dragConnect && (
            <line
              x1={dragConnect.x1}
              y1={dragConnect.y1}
              x2={dragConnect.x2}
              y2={dragConnect.y2}
              stroke="#9254de"
              strokeWidth={1.6}
              strokeDasharray="4 4"
            />
          )}
        </svg>
        {box && (
          <div
            style={{
              position: 'absolute',
              left: Math.min(box.x0, box.x1),
              top: Math.min(box.y0, box.y1),
              width: Math.abs(box.x1 - box.x0),
              height: Math.abs(box.y1 - box.y0),
              border: '1px dashed var(--fn-color-brand)',
              background: 'rgba(91, 143, 246, 0.12)',
              pointerEvents: 'none',
            }}
          />
        )}
        {graph.nodes.map((n) => {
          if (n.kind === 'start' || n.kind === 'end') {
            return (
              <div key={n.id} className="dag-pill" style={{ left: n.x, top: n.y, width: n.w, height: n.h }}>
                {n.title}
              </div>
            );
          }
          if (n.kind === 'branch-label') {
            return (
              <div
                key={n.id}
                className="dag-branch-label"
                style={{ left: n.x, top: n.y, width: n.w, height: n.h }}
                onMouseDown={(e) => e.stopPropagation()}
                onClick={() => onSelect?.(n.id.split('#')[0])}
                title="点击选中所在节点"
              >
                {n.title}
              </div>
            );
          }
          const st = states?.[n.id];
          const vis = st ? RUN_STATE_VISUAL[st.status] : undefined;
          const isSel = selected === n.id || connecting === n.id || multiSet.has(n.id);
          return (
            <div
              key={n.id}
              className={[
                'dag-node',
                `dag-node--${n.kind}`,
                n.invalid ? 'dag-node--invalid' : '',
                isSel ? 'dag-node--selected' : '',
                st ? `dag-node--st-${st.status}` : '',
              ]
                .filter(Boolean)
                .join(' ')}
              style={{ left: n.x, top: n.y, width: n.w, height: n.h, ['--dag-c' as string]: chainTypeMeta(n.kind)?.color }}
              onMouseDown={(e) => e.stopPropagation()}
              onClick={() => onSelect?.(n.id)}
              title={connecting === n.id ? '已选为连线源节点——点击目标节点完成连线' : n.title}
            >
              {vis && (
                <span
                  className={`dag-run-dot${st?.status === 'running' || st?.status === 'waiting' ? ' dag-run-dot--pulse' : ''}`}
                  style={{ background: vis.color }}
                  title={st?.branch ? `${vis.label}（${st.branch === 'then' ? '命中' : '未命中'}）` : vis.label}
                />
              )}
              <div className="dag-node-badge">{n.badge}</div>
              <div className="dag-node-title" title={n.title}>
                {n.title}
              </div>
              <div className="dag-node-sub" title={n.sub}>
                {n.sub}
              </div>
              {connectable && onConnectDragStart && (
                <div
                  title="拖拽到目标节点完成连线"
                  aria-label={`从 ${n.id} 拖拽连线`}
                  style={{
                    position: 'absolute',
                    left: '50%',
                    bottom: -5,
                    width: 10,
                    height: 10,
                    marginLeft: -5,
                    borderRadius: '50%',
                    background: 'var(--fn-color-brand, #e85d75)',
                    border: '2px solid var(--fn-bg-primary, #fff)',
                    cursor: 'crosshair',
                  }}
                  onMouseDown={(e) => {
                    e.stopPropagation();
                    e.preventDefault();
                    dragRef.current = { from: n.id };
                    setDragConnect({ from: n.id, x1: n.x + n.w / 2, y1: n.y + n.h, x2: n.x + n.w / 2, y2: n.y + n.h });
                    onConnectDragStart(n.id);
                  }}
                />
              )}
            </div>
          );
        })}
      </div>
      {graphMode
        ? (spec.nodes ?? []).length === 0 && <div className="dag-hint">{emptyHint ?? '空图：用左上「添加节点」放入第一个节点'}</div>
        : spec.steps.length === 0 && <div className="dag-hint">{emptyHint ?? '空链：用左上「添加节点」放入第一个步骤'}</div>}

    </div>
  );
});
