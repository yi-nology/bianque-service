// 血缘焦点子图布局（批次三百二十三）：三列确定性布局（专家/技能/MCP server），零依赖。
//
// 两条 wire 契约坑（agentkit lineage.Focus 实读钉档）：
// ① 边方向 = BFS 遍历序，**不是**语义方向——焦点在技能上时，到引用它的专家的边
//    wire 形态是 From=skill/To=expert。语义方向按 relation+端点 kind 归一：
//      skill:        expert → skill（专家挂技能）
//      grants:       expert → server（专家授予 MCP）
//      requires_mcp: skill  → server（技能依赖 MCP）
//    归一后图形态与焦点选择无关（同一子图从任何焦点查出的布局一致）。
// ② 无向邻接遍历会把同一条边发两次（A→B 与 B→A，深度≥2 时跨层再遇）——归一后
//    按 relation+双端点去重，否则叠加描边。
import type { LineageEdgeView, LineageNodeView, LineageView } from '../types/api';

export type LineageKind = 'expert' | 'skill' | 'server';

export const NODE_W = 150;
export const NODE_H = 30;
export const LAYOUT_W = 580;
const ROW_GAP = 42;
const COL_X = [20, 215, 410]; // 三列左上 x（expert/skill/server；LAYOUT_W - COL_X[2] - NODE_W = 20 对称）
const PAD_Y = 20;

export interface LineageNodePos {
  kind: LineageKind;
  name: string;
  x: number;
  y: number;
  cx: number;
  cy: number;
  isFocus: boolean;
}

export interface LineageEdgePos {
  from: LineageNodePos;
  to: LineageNodePos;
  // skill|grants|requires_mcp（未知 relation 原样透传）
  relation: string;
  // 三次贝塞尔 d（源列右缘 → 目标列左缘）
  path: string;
  // 触及当前焦点的边（加重渲染）
  hot: boolean;
}

export interface LineageLayout {
  nodes: LineageNodePos[];
  edges: LineageEdgePos[];
  width: number;
  height: number;
}

export const KIND_LABEL: Record<LineageKind, string> = {
  expert: '专家',
  skill: '技能',
  server: 'MCP',
};

export const RELATION_LABEL: Record<string, string> = {
  skill: '挂技能',
  grants: '授工具',
  requires_mcp: '依赖 MCP',
};

// colOf 列位归一：未知 kind 落中列（技能列）——容错不崩布局。
function colOf(kind: string): number {
  if (kind === 'expert') return 0;
  if (kind === 'server') return 2;
  return 1;
}

function asKind(kind: string): LineageKind {
  return kind === 'expert' || kind === 'server' ? kind : 'skill';
}

// semanticEdge wire 边 → 语义方向（文件头契约①）。端点 kind 不符预期时按 wire 原样
// （数据异常容错：宁可方向存疑也不丢边）。
export function semanticEdge(e: LineageEdgeView): { from: LineageNodeView; to: LineageNodeView; relation: string } {
  const a = e.from;
  const b = e.to;
  switch (e.relation) {
    case 'skill':
    case 'grants':
      if (a.kind === 'expert') return { from: a, to: b, relation: e.relation };
      if (b.kind === 'expert') return { from: b, to: a, relation: e.relation };
      return { from: a, to: b, relation: e.relation };
    case 'requires_mcp':
      if (a.kind === 'skill') return { from: a, to: b, relation: e.relation };
      if (b.kind === 'skill') return { from: b, to: a, relation: e.relation };
      return { from: a, to: b, relation: e.relation };
    default:
      return { from: a, to: b, relation: e.relation };
  }
}

const keyOf = (n: LineageNodeView): string => `${n.kind}\u0000${n.name}`;

// layoutLineage 确定性布局：列内按名字典序、列间垂直居中——同输入恒同输出（无随机、
// 无力导）。edges 已按契约①归一+契约②去重。
export function layoutLineage(view: LineageView): LineageLayout {
  const focusKey = keyOf(view.focus);
  // 列分桶（稳定序：先按 wire 序收集再字典排序）
  const cols: LineageNodeView[][] = [[], [], []];
  const seen = new Set<string>();
  for (const n of view.nodes ?? []) {
    const k = keyOf(n);
    if (seen.has(k)) continue;
    seen.add(k);
    cols[colOf(n.kind)].push(n);
  }
  for (const c of cols) c.sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));

  const maxRows = Math.max(1, ...cols.map((c) => c.length));
  const height = PAD_Y * 2 + (maxRows - 1) * ROW_GAP + NODE_H;

  const pos = new Map<string, LineageNodePos>();
  const nodes: LineageNodePos[] = [];
  cols.forEach((col, ci) => {
    const startY = PAD_Y + ((maxRows - col.length) * ROW_GAP) / 2;
    col.forEach((n, ri) => {
      const p: LineageNodePos = {
        kind: asKind(n.kind),
        name: n.name,
        x: COL_X[ci],
        y: startY + ri * ROW_GAP,
        cx: COL_X[ci] + NODE_W / 2,
        cy: startY + ri * ROW_GAP + NODE_H / 2,
        isFocus: keyOf(n) === focusKey,
      };
      pos.set(keyOf(n), p);
      nodes.push(p);
    });
  });

  const dedupe = new Set<string>();
  const edges: LineageEdgePos[] = [];
  for (const we of view.edges ?? []) {
    const se = semanticEdge(we);
    const fk = keyOf(se.from);
    const tk = keyOf(se.to);
    const dk = `${se.relation}\u0000${fk}\u0000${tk}`;
    if (dedupe.has(dk)) continue; // 契约②：双向重复/跨层再遇去重
    dedupe.add(dk);
    const from = pos.get(fk);
    const to = pos.get(tk);
    if (!from || !to || from === to) continue; // 端点缺失/自环：防御性跳过
    const x1 = from.x + NODE_W;
    const y1 = from.cy;
    const x2 = to.x;
    const y2 = to.cy;
    const xm = (x1 + x2) / 2;
    edges.push({
      from,
      to,
      relation: se.relation,
      path: `M ${x1} ${y1} C ${xm} ${y1} ${xm} ${y2} ${x2} ${y2}`,
      hot: fk === focusKey || tk === focusKey,
    });
  }
  // 稳定序：按 relation+双端点名（渲染层叠顺序确定）
  edges.sort((a, b) => {
    const ka = `${a.relation}\u0000${a.from.name}\u0000${a.to.name}`;
    const kb = `${b.relation}\u0000${b.from.name}\u0000${b.to.name}`;
    return ka < kb ? -1 : ka > kb ? 1 : 0;
  });

  return { nodes, edges, width: LAYOUT_W, height };
}

// truncateLabel 节点标签截断（SVG text 无自动省略；全名走 <title> 原生提示）。
export function truncateLabel(name: string, max = 17): string {
  return [...name].length > max ? `${[...name].slice(0, max - 1).join('')}…` : name;
}
