// ── DAG 拓扑布局（自顶向下分层；condition/parallel 分支横向展开）──
import { chainTypeMeta, stepType } from './types';
import type { ChainSpecVM, ChainStepVM, ChainWhenVM } from './types';

export interface DagNodeVM {
  id: string; // 步骤路径或 'start'/'end'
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
  bend?: number; // bypass 旁路边的横向弯曲偏移（绕开分支子块，防共线穿节点）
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
