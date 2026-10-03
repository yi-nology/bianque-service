// 拓扑图（部署/依赖关系）：纯 SVG——节点按 group 分层列排（组序=首现序，组内垂直居中）、
// 节点=圆角矩形+状态圆点+标签（warn/down 节点描边高亮），边=水平贝塞尔曲线+三角箭头
// （颜色随边状态；终点控制点与目标同高 ⇒ 入边方向恒水平，箭头按左右向直接取形）。
// 坐标基于 viewBox 计算，svg 以 width:100% 缩放，hover 走 <title> 原生提示，
// 与 Pie/Line/Bar 同一范式。两端可解析的边已在 utils/charts.ts 归一期保证。
// 节点 hover 高亮（报告内图表体验批次）：悬停节点 → 邻接边与对侧节点保持强调，
// 无关节点/边淡出——多列拓扑里一眼看清某个节点的上下游。
import { useMemo, useState } from 'react';
import type { ChartNodeStatus, ChartNodeVM, ChartSpecVM } from '../../types/domain';

type TopoSpec = Extract<ChartSpecVM, { kind: 'topo' }>;

// 状态色（与 charts.ts 调色板同族：绿/黄/橙；未知态用次级文本色）。
const STATUS_COLOR: Record<ChartNodeStatus, string> = { ok: '#3fb950', warn: '#fadb14', down: '#ff7a45' };
const STATUS_TEXT: Record<ChartNodeStatus, string> = { ok: '正常', warn: '警告', down: '异常' };
const statusColor = (s: ChartNodeStatus | undefined): string => (s ? STATUS_COLOR[s] : 'var(--text-secondary)');

const COL_W = 176; // 列宽（一个 group 一列）
const ROW_H = 46; // 组内节点步距
const NODE_W = 132;
const NODE_H = 32;
const PAD = 14;
const GROUP_GAP = 26; // 组标题行高（无任何 group 时整段省去，见 layout）

// fitLabel 按显示宽度截断：CJK 记 1、半角记 0.55，超宽尾部省略（SVG 文本不换行）。
function fitLabel(s: string, maxUnits = 9): string {
  let u = 0;
  let cut = s.length;
  for (let i = 0; i < s.length; i++) {
    u += /[\u2E80-\u9FFF\uF900-\uFAFF\uFF01-\uFF60]/.test(s[i]) ? 1 : 0.55;
    if (u > maxUnits) {
      cut = i;
      break;
    }
  }
  return cut < s.length ? `${s.slice(0, cut)}…` : s;
}

export function TopologyChart({ spec }: { spec: TopoSpec }) {
  const [hovered, setHovered] = useState<string | null>(null);
  const { cols, W, H, pos, showGroups } = useMemo(() => {
    const showGroups = spec.nodes.some((n) => n.group);
    const colIdx = new Map<string, number>();
    const cols: { name: string; nodes: ChartNodeVM[] }[] = [];
    for (const n of spec.nodes) {
      const g = showGroups ? n.group || '未分组' : '';
      let ci = colIdx.get(g);
      if (ci === undefined) {
        ci = cols.length;
        colIdx.set(g, ci);
        cols.push({ name: g, nodes: [] });
      }
      cols[ci].nodes.push(n);
    }
    const maxRows = Math.max(...cols.map((c) => c.nodes.length), 1);
    const W = Math.max(320, PAD * 2 + cols.length * COL_W);
    const H = PAD * 2 + (showGroups ? GROUP_GAP : 0) + maxRows * ROW_H;
    const pos = new Map<string, { x: number; y: number; node: ChartNodeVM }>();
    cols.forEach((col, ci) => {
      const y0 = PAD + (showGroups ? GROUP_GAP : 0) + Math.max(0, (maxRows * ROW_H - col.nodes.length * ROW_H) / 2);
      col.nodes.forEach((node, ri) => {
        pos.set(node.id, { x: PAD + ci * COL_W + (COL_W - NODE_W) / 2, y: y0 + ri * ROW_H, node });
      });
    });
    return { cols, W, H, pos, showGroups };
  }, [spec]);

  // hover 邻接判定：悬停节点 → 触碰它的边强调、对侧节点保持，无关元素淡出。
  const adj = useMemo(() => {
    if (!hovered) return null;
    const nodes = new Set<string>([hovered]);
    const edges = new Set<number>();
    spec.edges.forEach((e, i) => {
      if (e.from === hovered || e.to === hovered) {
        edges.add(i);
        nodes.add(e.from);
        nodes.add(e.to);
      }
    });
    return { nodes, edges };
  }, [hovered, spec.edges]);
  const dim = (id: string): number | undefined =>
    adj && !adj.nodes.has(id) ? 0.3 : undefined;
  const edgeOpacity = (i: number, base: number): number =>
    adj ? (adj.edges.has(i) ? Math.max(base, 0.95) : 0.12) : base;

  // 状态图例：任一节点/边带状态才出（纯健康拓扑不占位），三档全列布局稳定。
  const hasStatus = spec.nodes.some((n) => n.status) || spec.edges.some((e) => e.status);

  return (
    <div>
      <svg viewBox={`0 0 ${W} ${H}`} width="100%" role="img" aria-label={spec.title || '部署拓扑图'}>
        {/* 组标题（列首） */}
        {showGroups &&
          cols.map((col, ci) => (
            <text key={`g-${ci}`} x={PAD + ci * COL_W + COL_W / 2} y={PAD + 12} textAnchor="middle" fontSize={10} style={{ fill: 'var(--text-secondary)' }}>
              {col.name}
            </text>
          ))}
        {/* 边：源右缘中点 → 目标左缘中点的水平贝塞尔 + 同色箭头 */}
        {spec.edges.map((e, i) => {
          const p1 = pos.get(e.from);
          const p2 = pos.get(e.to);
          if (!p1 || !p2) return null;
          const sx = p1.x + NODE_W;
          const sy = p1.y + NODE_H / 2;
          const tx = p2.x;
          const ty = p2.y + NODE_H / 2;
          const dx = Math.max(28, Math.abs(tx - sx) / 2);
          const rightward = tx >= sx;
          const tip = rightward ? 1 : -1;
          const color = e.status ? STATUS_COLOR[e.status] : 'var(--text-secondary)';
          const opacity = edgeOpacity(i, e.status ? 0.9 : 0.4);
          const strong = Boolean(adj?.edges.has(i));
          return (
            <g key={`e-${i}`} style={{ transition: 'opacity .15s' }}>
              <path
                d={`M ${sx} ${sy} C ${sx + dx} ${sy}, ${tx - tip * dx} ${ty}, ${tx} ${ty}`}
                fill="none"
                stroke={color}
                strokeWidth={strong ? 2 : e.status === 'down' ? 1.8 : 1.2}
                strokeOpacity={opacity}
              >
                <title>{`${p1.node.label} → ${p2.node.label}${e.label ? `（${e.label}）` : ''}${e.status ? ` · ${STATUS_TEXT[e.status]}` : ''}`}</title>
              </path>
              <polygon points={`${tx},${ty} ${tx - tip * 9},${ty - 3.6} ${tx - tip * 9},${ty + 3.6}`} fill={color} fillOpacity={opacity} />
              {e.label && (
                <text x={(sx + tx) / 2} y={(sy + ty) / 2 - 4} textAnchor="middle" fontSize={9} style={{ fill: 'var(--text-secondary)', paintOrder: 'stroke' }} stroke="var(--bg-panel-soft)" strokeWidth={3}>
                  {e.label}
                </text>
              )}
            </g>
          );
        })}
        {/* 节点：状态圆点 + 标签；warn/down 描边高亮；hover 邻接高亮/无关节点淡出 */}
        {[...pos.values()].map(({ x, y, node }) => {
          const nodeDim = dim(node.id);
          const isHovered = hovered === node.id;
          return (
            <g
              key={node.id}
              style={{ opacity: nodeDim ?? 1, transition: 'opacity .15s', cursor: 'default' }}
              onMouseEnter={() => setHovered(node.id)}
              onMouseLeave={() => setHovered((h) => (h === node.id ? null : h))}
            >
              <rect
                x={x}
                y={y}
                width={NODE_W}
                height={NODE_H}
                rx={7}
                style={{ fill: 'var(--bg-panel-soft)' }}
                stroke={isHovered ? 'var(--primary, #1668dc)' : node.status && node.status !== 'ok' ? STATUS_COLOR[node.status] : 'var(--border)'}
                strokeWidth={isHovered ? 1.8 : node.status && node.status !== 'ok' ? 1.5 : 1}
              >
                <title>{`${node.label}${node.group && showGroups ? `（${node.group}）` : ''}${node.status ? ` · ${STATUS_TEXT[node.status]}` : ''}`}</title>
              </rect>
              <circle cx={x + 15} cy={y + NODE_H / 2} r={4} fill={statusColor(node.status)} />
              <text x={x + 26} y={y + NODE_H / 2 + 4} fontSize={11} style={{ fill: 'var(--text-strong)' }}>
                {fitLabel(node.label)}
              </text>
            </g>
          );
        })}
      </svg>
      {hasStatus && (
        <div style={{ display: 'flex', gap: 12, justifyContent: 'flex-end', marginTop: 2, fontSize: 10, color: 'var(--text-secondary)' }}>
          {(Object.keys(STATUS_TEXT) as ChartNodeStatus[]).map((s) => (
            <span key={s} style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
              <span style={{ width: 7, height: 7, borderRadius: '50%', background: STATUS_COLOR[s] }} />
              {STATUS_TEXT[s]}
            </span>
          ))}
        </div>
      )}
    </div>
  );
}
