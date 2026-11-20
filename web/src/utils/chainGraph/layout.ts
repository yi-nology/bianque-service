// ── DAG 拓扑布局（v3 图模型：nodes/edges 分层 + 重心排序 + 防重叠）──
// v2 树布局 buildChainGraph 已随单模型化删除（批621）。
import { chainTypeMeta, graphNodeType } from './types';
import type { GraphEdgeVM, GraphNodeVM } from './types';

export interface DagNodeVM {
  id: string; // 节点 id，或 '#start'/'#end'
  kind: string; // 节点类型或 start|end
  badge: string; // 类型短标（专家/工具/…）
  title: string;
  sub: string;
  x: number;
  y: number;
  w: number;
  h: number;
  invalid: boolean; // 校验清单命中此节点
}

export interface DagEdgeVM {
  from: string;
  to: string;
  label: string;
  cls: 'flow' | 'then' | 'else' | 'branch' | 'join' | 'bypass';
  /**
   * 边的**端口**（图模型 edge.port；空=普通 out 边）。
   *
   * ⭐ 为什么留着（批次四百二十一）：`cls` 是 port 的**视觉映射**（fail→branch、
   * default→else、其它 case→then、out→flow）⇒ **从 cls 推不出原 port**
   * （多个 case id 都映射成 'then'）⇒ 运行态「哪条边被激活」需要原 port 才能判。
   */
  port?: string;
  bend?: number; // bypass 旁路边的横向弯曲偏移（绕开分支子块，防共线穿节点）
  id?: string; // 边 id（图模型：e{下标}，供选中/删除定位）
  invalid?: boolean; // 校验清单命中此边
}

export interface DagGraphVM {
  nodes: DagNodeVM[];
  edges: DagEdgeVM[];
  width: number;
  height: number;
}

export const DAG_NODE_W = 208;
export const DAG_NODE_H = 64;

function excerpt(s: string, n = 26): string {
  const t = s.replace(/\s+/g, ' ').trim();
  return t.length > n ? `${t.slice(0, n)}…` : t;
}

export function stepBadgeText(kind: string): string {
  return chainTypeMeta(kind)?.label ?? kind;
}

// ── 边曲线几何（长边视觉：直线穿节点 ⇒ 改成中点偏移的曲线）──
//
// 短边（横向跨度小）：保持竖向 S 形三次贝塞尔（两列之间的常规落线）。
// 长边（横向跨度大）：控制点 = 中点 + 法向偏移 ⇒ 曲线**中点明显偏离直线**，
// 从两列之间横穿时绕开中间的节点行。低成本视觉改善，不做完备边路由。
export const EDGE_LONG_DX = 140; // 横向跨度超过它算长边
export const EDGE_BOW_MAX = 160; // 弓出上限（再大就飘出画布了）

export interface EdgeCurveVM {
  d: string; // SVG path
  mid: { x: number; y: number }; // 曲线中点（标签落点）
}

export function edgeCurve(x1: number, y1: number, x2: number, y2: number): EdgeCurveVM {
  const dx = x2 - x1;
  const dy = y2 - y1;
  if (Math.abs(dx) <= EDGE_LONG_DX) {
    const d = Math.max(24, (y2 - y1) / 2);
    return {
      d: `M ${x1} ${y1} C ${x1} ${y1 + d}, ${x2} ${y2 - d}, ${x2} ${y2}`,
      mid: { x: (x1 + x2) / 2, y: (y1 + y2) / 2 },
    };
  }
  // 法向（垂直于走向）偏移：弓向行进方向的左侧，长短边读图一致。
  const len = Math.hypot(dx, dy) || 1;
  const nx = -dy / len;
  const ny = dx / len;
  const bow = Math.min(len * 0.18, EDGE_BOW_MAX);
  const cx = (x1 + x2) / 2 + nx * bow;
  const cy = (y1 + y2) / 2 + ny * bow;
  return {
    d: `M ${x1} ${y1} Q ${cx} ${cy} ${x2} ${y2}`,
    // 二次贝塞尔 t=0.5：0.25·P0 + 0.5·C + 0.25·P2
    mid: { x: 0.25 * x1 + 0.5 * cx + 0.25 * x2, y: 0.25 * y1 + 0.5 * cy + 0.25 * y2 },
  };
}

// 校验问题（Go 文案前缀，嵌套段为 steps[a].steps[b]——Go 路径不含 then/else 段名）
// → 节点路径集合，供画布标红。歧义段按 then 优先、else 兜底落位；并行段显式带 branches[b]；
// 全链级问题（如扁平总数超限）不产出路径。
// 一个步骤占据的横向宽度（有分支的节点 = 分支块宽度和）。
// 纵向铺开一段步骤序列；extent 为可用横向宽度，节点居中于自己的子树宽度。
// 分支列头（命中/未命中/分支名）作为 branch-label 节点落在各子块顶部，点击选中父节点。
// 步骤树 → 画布拓扑（start/end 端点收拢空 else 旁路与链终汇流）。
// ── v3 图模型布局：直接吃 nodes/edges（不再由树推导）──
//
// 分层 = 最长路径（拓扑序松弛）；层内排序 = 重心法（barycenter）四轮扫；
// 横向 = 父节点重心对齐 + 防重叠右推。规模小（≤20 节点），精度够用即可。

const GRAPH_GAP_X = 40;
const GRAPH_GAP_Y = 58;
const GRAPH_PAD = 24;
const GRAPH_PILL_W = 148;
const GRAPH_PILL_H = 32;
// 端点 id 用 '#' 前缀——节点 id 字符集是 [A-Za-z0-9_-]，不会撞车。
const GRAPH_START_ID = '#start';
const GRAPH_END_ID = '#end';

function graphNodeTexts(n: GraphNodeVM, expertNames?: Record<string, string>): { title: string; sub: string } {
  const t = graphNodeType(n);
  let title = n.title ?? '';
  let detail = '';
  switch (t) {
    case 'agent': {
      const slug = n.agent || '';
      title = title || expertNames?.[slug] || (slug ? (slug.includes('/') ? (slug.split('/').pop() as string) : slug) : '（未选专家）');
      detail = n.skill ? `钉·${n.skill}` : n.instruction ? excerpt(n.instruction) : '（缺指令）';
      break;
    }
    case 'tool': {
      title = title || n.tool || '（未选工具）';
      detail = n.args && Object.keys(n.args).length > 0 ? excerpt(Object.keys(n.args).join(' ')) : '只读 MCP 工具';
      break;
    }
    case 'condition': {
      const cases = n.cases ?? [];
      title = title || `${cases.length} 分支`;
      detail = cases.map((c) => c.id).filter(Boolean).join(' · ') || '（缺 cases）';
      break;
    }
    case 'approval': {
      title = title || (n.prompt ? excerpt(n.prompt) : '（缺问语）');
      detail = '人工闸门';
      break;
    }
    case 'notify': {
      title = title || (n.message ? excerpt(n.message) : '（缺文案）');
      detail = 'IM 通知';
      break;
    }
    case 'execute': {
      const first = n.steps?.[0] ?? '';
      title = title || (first ? excerpt(first, 24) : '（缺命令）');
      detail = n.reason ? excerpt(n.reason) : '预置处置';
      break;
    }
    default:
      title = title || `未知类型 ${n.type}`;
  }
  // 副行带节点 id：id 是稳定锚点（事件/续跑/变量引用都按它），画布上必须一眼可见。
  return { title, sub: n.id ? `${n.id} · ${detail}` : detail };
}

// 分层（最长路径）。环图下迭代封顶——环已由校验清单单独报错，布局只需能画出来。
function graphLayers(nodes: GraphNodeVM[], edges: GraphEdgeVM[]): Map<string, number> {
  const layer = new Map<string, number>();
  for (const n of nodes) layer.set(n.id, 0);
  const rel = edges.filter((e) => layer.has(e.from) && layer.has(e.to) && e.from !== e.to);
  for (let iter = 0; iter <= nodes.length; iter++) {
    let changed = false;
    for (const e of rel) {
      const want = (layer.get(e.from) ?? 0) + 1;
      if (want > (layer.get(e.to) ?? 0)) {
        layer.set(e.to, want);
        changed = true;
      }
    }
    if (!changed) break;
  }
  return layer;
}

// 重心排序：四轮（上/下交替），减少交叉。
function graphOrder(
  layerOf: Map<string, number>,
  nodes: GraphNodeVM[],
  edges: GraphEdgeVM[],
): string[][] {
  const maxLayer = Math.max(0, ...[...layerOf.values()]);
  const buckets: string[][] = Array.from({ length: maxLayer + 1 }, () => []);
  for (const n of nodes) buckets[layerOf.get(n.id) ?? 0].push(n.id);
  const preds = new Map<string, string[]>();
  const succs = new Map<string, string[]>();
  for (const e of edges) {
    if (!layerOf.has(e.from) || !layerOf.has(e.to)) continue;
    (preds.get(e.to) ?? preds.set(e.to, []).get(e.to)!).push(e.from);
    (succs.get(e.from) ?? succs.set(e.from, []).get(e.from)!).push(e.to);
  }
  let order = buckets.map((b) => [...b]);
  for (let pass = 0; pass < 4; pass++) {
    const down = pass % 2 === 0;
    const pos = new Map<string, number>();
    order.forEach((l) => l.forEach((id, i) => pos.set(id, i)));
    const next = order.map((l) => [...l]);
    for (let li = 0; li < order.length; li++) {
      const refLayer = down ? li - 1 : li + 1;
      if (refLayer < 0 || refLayer >= order.length) continue;
      const refPos = new Map<string, number>();
      order[refLayer].forEach((id, i) => refPos.set(id, i));
      const bary = new Map<string, number>();
      for (const id of order[li]) {
        const ns = (down ? preds.get(id) : succs.get(id)) ?? [];
        const vals = ns.map((n) => refPos.get(n)).filter((v): v is number => v !== undefined);
        bary.set(id, vals.length ? vals.reduce((a, b) => a + b, 0) / vals.length : (pos.get(id) ?? 0));
      }
      next[li] = [...order[li]].sort((a, b) => (bary.get(a) ?? 0) - (bary.get(b) ?? 0) || (pos.get(a) ?? 0) - (pos.get(b) ?? 0));
    }
    order = next;
  }
  return order;
}

// 图模型画布拓扑（v3）。start/end 端点收拢入口与汇流，形态与 v2 画布同款。
export function buildGraphDag(
  nodes: GraphNodeVM[],
  edges: GraphEdgeVM[],
  opts?: { expertNames?: Record<string, string>; problems?: string[] },
): DagGraphVM {
  const problems = opts?.problems ?? [];
  const invalidIds = new Set<string>();
  const invalidEdges = new Set<number>();
  problems.forEach((p) => {
    const m = /^nodes\[\d+\]\(([^)]*)\)/.exec(p);
    if (m) invalidIds.add(m[1]);
    const e = /^edges\[(\d+)\]/.exec(p);
    if (e) invalidEdges.add(Number(e[1]));
  });

  const layerOf = graphLayers(nodes, edges);
  const order = graphOrder(layerOf, nodes, edges);
  const xOf = new Map<string, number>();
  const preds = new Map<string, string[]>();
  for (const e of edges) {
    if (!layerOf.has(e.from) || !layerOf.has(e.to)) continue;
    (preds.get(e.to) ?? preds.set(e.to, []).get(e.to)!).push(e.from);
  }
  const stepX = DAG_NODE_W + GRAPH_GAP_X;
  order.forEach((layer, li) => {
    if (li === 0) {
      layer.forEach((id, i) => xOf.set(id, GRAPH_PAD + i * stepX));
      return;
    }
    // 理想位置 = 上游重心；同层按理想位置排序后右推消重叠，再整体平移对齐重心
    const ideal = layer.map((id) => {
      const ps = (preds.get(id) ?? []).map((p) => xOf.get(p)).filter((v): v is number => v !== undefined);
      return ps.length ? ps.reduce((a, b) => a + b, 0) / ps.length : GRAPH_PAD;
    });
    const idx = layer.map((id, i) => i).sort((a, b) => ideal[a] - ideal[b] || a - b);
    const xs = new Array<number>(layer.length).fill(0);
    let cur = ideal[idx[0]] ?? GRAPH_PAD;
    idx.forEach((k, rank) => {
      if (rank > 0) cur = Math.max(cur + stepX, ideal[k]);
      xs[k] = cur;
    });
    // 整体平移：让本层重心对齐上游重心（不回退到画布左边）
    const meanIdeal = ideal.reduce((a, b) => a + b, 0) / Math.max(1, ideal.length);
    const meanX = xs.reduce((a, b) => a + b, 0) / Math.max(1, xs.length);
    let shift = meanIdeal - meanX;
    const minX = Math.min(...xs);
    if (minX + shift < GRAPH_PAD) shift = GRAPH_PAD - minX;
    layer.forEach((id, i) => xOf.set(id, xs[i] + shift));
  });

  const ctxNodes: DagNodeVM[] = [];
  const ctxEdges: DagEdgeVM[] = [];
  const maxLayer = order.length - 1;
  nodes.forEach((n) => {
    const li = layerOf.get(n.id) ?? 0;
    const texts = graphNodeTexts(n, opts?.expertNames);
    ctxNodes.push({
      id: n.id,
      kind: graphNodeType(n),
      badge: stepBadgeText(graphNodeType(n)),
      title: texts.title,
      sub: texts.sub,
      x: xOf.get(n.id) ?? GRAPH_PAD,
      y: GRAPH_PAD + GRAPH_PILL_H + GRAPH_GAP_Y + li * (DAG_NODE_H + GRAPH_GAP_Y),
      w: DAG_NODE_W,
      h: DAG_NODE_H,
      invalid: invalidIds.has(n.id),
    });
  });
  edges.forEach((e, i) => {
    const port = e.port || '';
    ctxEdges.push({
      id: `e${i}`,
      from: e.from,
      to: e.to,
      label: port && port !== 'out' ? port : '',
      cls: port === 'fail' ? 'branch' : port === 'default' ? 'else' : port && port !== 'out' ? 'then' : 'flow',
      port: port || undefined,
      invalid: invalidEdges.has(i),
    });
  });

  // 入口/汇流端点（与 v2 画布同款形态）
  const hasIn = new Set(edges.map((e) => e.to));
  const hasOut = new Set(edges.map((e) => e.from));
  const roots = nodes.filter((n) => !hasIn.has(n.id)).map((n) => n.id);
  const sinks = nodes.filter((n) => !hasOut.has(n.id)).map((n) => n.id);
  const width = Math.max(DAG_NODE_W, ...[...xOf.values()].map((x) => x + DAG_NODE_W)) + GRAPH_PAD;
  const centerX = GRAPH_PAD + (width - GRAPH_PAD * 2) / 2;
  const rootY = GRAPH_PAD + GRAPH_PILL_H + GRAPH_GAP_Y;
  const endY = rootY + (maxLayer + 1) * (DAG_NODE_H + GRAPH_GAP_Y);

  const out: DagGraphVM = {
    nodes: [
      {
        id: GRAPH_START_ID,
        kind: 'start',
        badge: '',
        title: '触发输入',
        sub: '',
        x: centerX - GRAPH_PILL_W / 2,
        y: GRAPH_PAD,
        w: GRAPH_PILL_W,
        h: GRAPH_PILL_H,
        invalid: false,
      },
      ...ctxNodes,
      {
        id: GRAPH_END_ID,
        kind: 'end',
        badge: '',
        title: '链终',
        sub: '',
        x: centerX - GRAPH_PILL_W / 2,
        y: endY,
        w: GRAPH_PILL_W,
        h: GRAPH_PILL_H,
        invalid: false,
      },
    ],
    edges: [
      ...roots.map((id) => ({ id: `s-${id}`, from: GRAPH_START_ID, to: id, label: '', cls: 'flow' as const })),
      ...ctxEdges,
      ...sinks.map((id) => ({ id: `x-${id}`, from: id, to: GRAPH_END_ID, label: '', cls: 'join' as const })),
    ],
    width,
    height: endY + GRAPH_PILL_H + GRAPH_PAD,
  };
  return out;
}
