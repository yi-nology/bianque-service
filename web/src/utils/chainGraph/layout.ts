// ── DAG 拓扑布局（自顶向下分层；condition/parallel 分支横向展开）──
//
// 两套布局共存：buildChainGraph = v2 树模型（步骤树推 DAG 形状）；
// buildGraphDag = v3 图模型（直接吃 nodes/edges —— 分层 + 重心排序 + 防重叠）。
import { chainTypeMeta, graphNodeType, stepType } from './types';
import type { ChainSpecVM, ChainStepVM, ChainWhenVM, GraphEdgeVM, GraphNodeVM } from './types';

export interface DagNodeVM {
  id: string; // 步骤路径（v2）或节点 id（v3），或 'start'/'end'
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
const DAG_GAP_X = 36;
const DAG_GAP_Y = 58;
const DAG_PAD = 24;
const DAG_PILL_H = 32;
const DAG_PILL_W = 148;
const DAG_HEADER_H = 22; // 分支列头标签高（命中/未命中/分支名）

function excerpt(s: string, n = 26): string {
  const t = s.replace(/\s+/g, ' ').trim();
  return t.length > n ? `${t.slice(0, n)}…` : t;
}

function whenText(w: ChainWhenVM): string {
  let v = '';
  if (Array.isArray(w.value)) v = w.value.join('/');
  else if (typeof w.value === 'boolean') v = w.value ? 'true' : 'false';
  else if (w.value !== undefined && w.value !== null) v = String(w.value);
  return `${w.field} ${w.op} ${v}`;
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

function stepTexts(s: ChainStepVM, expertNames?: Record<string, string>): { title: string; sub: string } {
  const t = stepType(s);
  switch (t) {
    case 'agent': {
      const slug = s.agent || '（未选专家）';
      const name = expertNames?.[slug];
      const title = name || (slug.includes('/') ? slug.split('/').pop()! : slug);
      // 钉技能时副行优先显示「钉·技能名」（流程确定性一眼可见），指令其次
      const sub = s.skill
        ? `钉·${s.skill}`
        : s.instruction
          ? excerpt(s.instruction)
          : '（缺指令）';
      return { title, sub };
    }
    case 'tool':
      return {
        title: s.tool || '（未选工具）',
        sub: s.args && Object.keys(s.args).length > 0 ? excerpt(Object.keys(s.args).join(' ')) : '只读 MCP 工具',
      };
    case 'condition':
      return { title: s.when ? whenText(s.when) : '（缺 when）', sub: '确定性判定' };
    case 'approval':
      return { title: s.prompt ? excerpt(s.prompt) : '（缺问语）', sub: '人工闸门' };
    case 'notify':
      return { title: s.message ? excerpt(s.message) : '（缺文案）', sub: 'IM 通知' };
    case 'execute': {
      const first = s.steps?.[0] ?? '（缺命令）';
      const more = (s.steps?.length ?? 0) > 1 ? ` 等 ${s.steps!.length} 条` : '';
      return { title: excerpt(`${first}${more}`, 30), sub: s.reason ? excerpt(s.reason) : '预置处置' };
    }
    case 'parallel': {
      const names = (s.branches ?? []).map((b, i) => b.name || `分支${i + 1}`);
      return { title: `${s.branches?.length ?? 0} 路并行`, sub: excerpt(names.join(' · ')) };
    }
    default:
      return { title: `未知类型 ${s.type}`, sub: '' };
  }
}

// 校验问题（Go 文案前缀，嵌套段为 steps[a].steps[b]——Go 路径不含 then/else 段名）
// → 节点路径集合，供画布标红。歧义段按 then 优先、else 兜底落位；并行段显式带 branches[b]；
// 全链级问题（如扁平总数超限）不产出路径。
export function problemNodePaths(problems: string[], steps: ChainStepVM[]): Set<string> {
  const out = new Set<string>();
  const head = /^steps\[(\d+)\]((?:\.steps\[\d+\]|\.branches\[\d+\]\.steps\[\d+\])*)/;
  const segRe = /\.steps\[(\d+)\]|\.branches\[(\d+)\]\.steps\[(\d+)\]/g;
  for (const problem of problems) {
    const m = problem.match(head);
    if (!m) continue;
    let path = m[1];
    let cur: ChainStepVM | undefined = steps[Number(m[1])];
    let mm: RegExpExecArray | null;
    segRe.lastIndex = 0;
    while ((mm = segRe.exec(m[2])) !== null) {
      if (!cur) break;
      if (mm[1] !== undefined) {
        const k = Number(mm[1]);
        if (cur.then && k < cur.then.length) {
          path += `/then/${k}`;
          cur = cur.then[k];
        } else if (cur.else && k < cur.else.length) {
          path += `/else/${k}`;
          cur = cur.else[k];
        } else break;
      } else {
        const b = Number(mm[2]);
        const k = Number(mm[3]);
        path += `/branch/${b}/${k}`;
        cur = cur.branches?.[b]?.steps?.[k];
      }
    }
    out.add(path);
  }
  return out;
}

interface BlockGeom {
  w: number;
  h: number;
  entries: string[]; // 顶部入口节点（承接上一步的汇流边）
  exits: string[]; // 底部出口节点（流向下一步或链终）
  bypass: { id: string; label: string; bend: number }[]; // 空 else 的旁路（condition → 下一步，bend=侧弧偏移）
}

interface LayoutCtx {
  nodes: DagNodeVM[];
  edges: DagEdgeVM[];
  expertNames?: Record<string, string>;
  invalidPaths: Set<string>;
}

// 一个步骤占据的横向宽度（有分支的节点 = 分支块宽度和）。
function stepBlockWidth(s: ChainStepVM): number {
  const t = stepType(s);
  if (t === 'condition') {
    const blocks = [s.then ?? [], s.else ?? []].filter((b) => b.length > 0);
    const sum = blocks.reduce((acc, b) => acc + listWidth(b), 0) + Math.max(0, blocks.length - 1) * DAG_GAP_X;
    return Math.max(DAG_NODE_W, sum);
  }
  if (t === 'parallel') {
    const blocks = (s.branches ?? []).map((b) => b.steps ?? []);
    const sum = blocks.reduce((acc, b) => acc + listWidth(b), 0) + Math.max(0, blocks.length - 1) * DAG_GAP_X;
    return Math.max(DAG_NODE_W, sum);
  }
  return DAG_NODE_W;
}

function listWidth(steps: ChainStepVM[]): number {
  return steps.reduce((acc, s) => Math.max(acc, stepBlockWidth(s)), 0);
}

// 纵向铺开一段步骤序列；extent 为可用横向宽度，节点居中于自己的子树宽度。
// 分支列头（命中/未命中/分支名）作为 branch-label 节点落在各子块顶部，点击选中父节点。
function layoutList(steps: ChainStepVM[], x: number, y: number, extent: number, prefix: string, ctx: LayoutCtx): BlockGeom {
  let cy = y;
  let entries: string[] = [];
  let exits: string[] = [];
  let bypass: { id: string; label: string; bend: number }[] = [];
  steps.forEach((s, i) => {
    const id = prefix ? `${prefix}/${i}` : `${i}`;
    const t = stepType(s);
    const cx = x + extent / 2;
    const texts = stepTexts(s, ctx.expertNames);
    ctx.nodes.push({
      id,
      kind: t,
      badge: stepBadgeText(t),
      title: texts.title,
      sub: texts.sub,
      x: cx - DAG_NODE_W / 2,
      y: cy,
      w: DAG_NODE_W,
      h: DAG_NODE_H,
      invalid: ctx.invalidPaths.has(id),
    });
    for (const e of exits) ctx.edges.push({ from: e, to: id, label: '', cls: 'join' });
    for (const b of bypass) ctx.edges.push({ from: b.id, to: id, label: b.label, cls: 'bypass', bend: b.bend });
    exits = [];
    bypass = [];
    if (entries.length === 0) entries = [id];

    let rowBottom = cy + DAG_NODE_H;
    if (t === 'condition' || t === 'parallel') {
      const children:
        | { steps: ChainStepVM[]; label: string; cls: 'then' | 'else' | 'branch'; headerId: string; bi: number }[]
        | undefined =
        t === 'condition'
          ? [
              { steps: s.then ?? [], label: '命中', cls: 'then' as const, headerId: `${id}#then`, bi: 0 },
              { steps: s.else ?? [], label: '未命中', cls: 'else' as const, headerId: `${id}#else`, bi: 1 },
            ]
          : (s.branches ?? []).map((b, bi) => ({
              steps: b.steps ?? [],
              label: b.name || `分支${bi + 1}`,
              cls: 'branch' as const,
              headerId: `${id}#branch/${bi}`,
              bi,
            }));
      if (children) {
        const nonEmpty = children.filter((c) => c.steps.length > 0);
        const innerW =
          nonEmpty.reduce((acc, c) => acc + listWidth(c.steps), 0) + Math.max(0, nonEmpty.length - 1) * DAG_GAP_X;
        const headerY = cy + DAG_NODE_H + DAG_GAP_Y;
        const childY = headerY + DAG_HEADER_H + 10;
        let childX = x + (extent - innerW) / 2;
        let maxH = 0;
        const childExits: string[] = [];
        for (const c of children) {
          if (c.steps.length === 0) {
            // 空 else = 未命中直通下一步（校验只强制 then 非空，空 else 合法）；
            // 弯曲量取非空子块半宽，保证侧弧绕开分支区域不穿节点
            if (t === 'condition' && c.cls === 'else') {
              const widest = Math.max(0, ...nonEmpty.map((n) => listWidth(n.steps)));
              bypass.push({ id, label: '未命中', bend: widest / 2 + 28 });
            }
            continue;
          }
          ctx.nodes.push({
            id: c.headerId,
            kind: 'branch-label',
            badge: '',
            title: c.label,
            sub: '',
            x: childX + 2,
            y: headerY,
            w: 76,
            h: DAG_HEADER_H,
            invalid: false,
          });
          const cw = listWidth(c.steps);
          const geom = layoutList(c.steps, childX, childY, cw, `${id}/${t === 'condition' ? c.cls : `branch/${c.bi}`}`, ctx);
          for (const e of geom.entries) ctx.edges.push({ from: id, to: e, label: '', cls: c.cls });
          childExits.push(...geom.exits);
          bypass.push(...geom.bypass);
          childX += cw + DAG_GAP_X;
          maxH = Math.max(maxH, DAG_HEADER_H + 10 + geom.h);
        }
        exits = childExits;
        rowBottom = headerY + maxH;
      }
    } else {
      exits = [id];
    }
    cy = rowBottom + DAG_GAP_Y;
  });
  return { w: extent, h: steps.length > 0 ? cy - DAG_GAP_Y - y : 0, entries, exits, bypass };
}

// 步骤树 → 画布拓扑（start/end 端点收拢空 else 旁路与链终汇流）。
export function buildChainGraph(
  spec: ChainSpecVM,
  opts?: { expertNames?: Record<string, string>; problems?: string[] },
): DagGraphVM {
  const invalidPaths = problemNodePaths(opts?.problems ?? [], spec.steps);
  const ctx: LayoutCtx = { nodes: [], edges: [], expertNames: opts?.expertNames, invalidPaths };
  const extent = Math.max(listWidth(spec.steps), DAG_NODE_W);
  const centerX = DAG_PAD + extent / 2;

  ctx.nodes.push({
    id: 'start',
    kind: 'start',
    badge: '',
    title: '触发输入',
    sub: '',
    x: centerX - DAG_PILL_W / 2,
    y: DAG_PAD,
    w: DAG_PILL_W,
    h: DAG_PILL_H,
    invalid: false,
  });
  const rootY = DAG_PAD + DAG_PILL_H + DAG_GAP_Y;
  const geom = layoutList(spec.steps, DAG_PAD, rootY, extent, '', ctx);
  for (const e of geom.entries) ctx.edges.push({ from: 'start', to: e, label: '', cls: 'flow' });

  const endY = rootY + geom.h + DAG_GAP_Y;
  ctx.nodes.push({
    id: 'end',
    kind: 'end',
    badge: '',
    title: '链终',
    sub: '',
    x: centerX - DAG_PILL_W / 2,
    y: endY,
    w: DAG_PILL_W,
    h: DAG_PILL_H,
    invalid: false,
  });
  for (const e of geom.exits) ctx.edges.push({ from: e, to: 'end', label: '', cls: 'join' });
  for (const b of geom.bypass) ctx.edges.push({ from: b.id, to: 'end', label: b.label, cls: 'bypass', bend: b.bend });

  return { nodes: ctx.nodes, edges: ctx.edges, width: extent + DAG_PAD * 2, height: endY + DAG_PILL_H + DAG_PAD };
}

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
