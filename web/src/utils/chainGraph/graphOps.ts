// ── 图模型编辑算子（v3）+ 树模型遗留算子（v2）──
//
// 分片说明（spec §5.10：treeOps.ts → graphOps.ts）：
//   - 【图算子】v3 图模型：增删节点 / 连边 / 断边 / 环检测预判 / 改 id 同步边 / 上游集合；
//   - 【树算子】v2 树模型遗留：路径寻址与树编辑（存量模板在迁移完成前仍走这条路，
//     一行不改地保留——两套模型并存期，v2 路径不许退化）。
//
// 纪律：图算子全部是**纯函数 + 原地改传入数组**（调用方负责 clone → mutate → set），
// 与既有树算子同款；返回 {ok, reason} 的操作失败时不改数据（半截写入比拒绝更坏）。
import { newStep } from './spec';
import { GRAPH_CASE_DEFAULT, GRAPH_PORT_FAIL, GRAPH_PORT_OUT, graphNodeType, stepType } from './types';
import type { ChainStepVM, GraphCaseVM, GraphEdgeVM, GraphNodeVM } from './types';

// ═══════════════ v3 图模型算子 ═══════════════

export interface GraphOpResult {
  ok: boolean;
  reason?: string;
}

// 深拷贝（链/图都很小，JSON 往返足够；args 模板值本就是 JSON 可表达的标量）。
export function cloneGraph(nodes: GraphNodeVM[], edges: GraphEdgeVM[]): { nodes: GraphNodeVM[]; edges: GraphEdgeVM[] } {
  return {
    nodes: JSON.parse(JSON.stringify(nodes)) as GraphNodeVM[],
    edges: JSON.parse(JSON.stringify(edges)) as GraphEdgeVM[],
  };
}

// 新节点 id 生成（n1、n2… 递增，跳过已占用）：id 是稳定锚点，不能撞车。
export function nextGraphNodeId(nodes: GraphNodeVM[]): string {
  const used = new Set(nodes.map((n) => n.id));
  let max = 0;
  for (const id of used) {
    const m = /^n(\d+)$/.exec(id);
    if (m) max = Math.max(max, Number(m[1]));
  }
  let i = max + 1;
  while (used.has(`n${i}`)) i++;
  return `n${i}`;
}

// 节点 id 改名（改 id 要同步边上的 from/to——id 是事件/续跑锚点，两面必须同口径）。
export function renameGraphNode(nodes: GraphNodeVM[], edges: GraphEdgeVM[], oldId: string, newId: string): GraphOpResult {
  if (!newId) return { ok: false, reason: '节点 id 不能为空' };
  if (oldId === newId) return { ok: true };
  if (nodes.some((n) => n.id === newId)) return { ok: false, reason: `节点 id ${newId} 已存在` };
  const node = nodes.find((n) => n.id === oldId);
  if (!node) return { ok: false, reason: `节点 ${oldId} 不存在` };
  node.id = newId;
  for (const e of edges) {
    if (e.from === oldId) e.from = newId;
    if (e.to === oldId) e.to = newId;
  }
  return { ok: true };
}

// 删节点（连带摘掉它的出入边——留着就是悬空边）。
export function removeGraphNode(nodes: GraphNodeVM[], edges: GraphEdgeVM[], id: string): GraphOpResult {
  const idx = nodes.findIndex((n) => n.id === id);
  if (idx < 0) return { ok: false, reason: `节点 ${id} 不存在` };
  nodes.splice(idx, 1);
  for (let i = edges.length - 1; i >= 0; i--) {
    if (edges[i].from === id || edges[i].to === id) edges.splice(i, 1);
  }
  return { ok: true };
}

// 节点的上游集合（祖先，自身不算）——变量引用合法性的判据面。
//
// 传递闭包（不只是直接前驱）：「上游」= 存在 任一路径 指向它——并行分支之间的
// 互引要经汇聚节点，说的就是「不是直接前驱也不算数」。
export function upstreamNodeIds(nodes: GraphNodeVM[], edges: GraphEdgeVM[], id: string): string[] {
  const byId = new Set(nodes.map((n) => n.id));
  const preds = new Map<string, string[]>();
  for (const e of edges) {
    if (!byId.has(e.from) || !byId.has(e.to)) continue;
    const list = preds.get(e.to) ?? [];
    list.push(e.from);
    preds.set(e.to, list);
  }
  const anc = new Set<string>();
  const seen = new Set<string>();
  const stack = [...(preds.get(id) ?? [])];
  while (stack.length > 0) {
    const cur = stack.pop() as string;
    if (seen.has(cur)) continue;
    seen.add(cur);
    anc.add(cur);
    for (const p of preds.get(cur) ?? []) stack.push(p);
  }
  return [...anc].sort();
}

// 加边 from→to 会不会成环？——成环即拒（链不接受回边；条件回边见路线 R5）。
// 判据：已存在 to→…→from 的路径（from 的祖先含 to）⇒ 加这条边闭环。
export function wouldCreateCycle(nodes: GraphNodeVM[], edges: GraphEdgeVM[], from: string, to: string): boolean {
  if (from === to) return true;
  return upstreamNodeIds(nodes, edges, from).includes(to);
}

// 连边（防环 + 重复边检查；失败不改数据）。
export function connectGraphEdge(
  nodes: GraphNodeVM[],
  edges: GraphEdgeVM[],
  from: string,
  to: string,
  port?: string,
): GraphOpResult {
  if (!from || !to) return { ok: false, reason: '起止节点不能为空' };
  if (from === to) return { ok: false, reason: '不能连到自身（自环）' };
  if (!nodes.some((n) => n.id === from)) return { ok: false, reason: `源节点 ${from} 不存在` };
  if (!nodes.some((n) => n.id === to)) return { ok: false, reason: `目标节点 ${to} 不存在` };
  if (wouldCreateCycle(nodes, edges, from, to))
    return { ok: false, reason: `会形成环：${to} 已是 ${from} 的上游（链不接受回边）` };
  const p = port || GRAPH_PORT_OUT;
  if (edges.some((e) => e.from === from && e.to === to && (e.port || GRAPH_PORT_OUT) === p))
    return { ok: false, reason: '这条边已存在' };
  edges.push(p === GRAPH_PORT_OUT ? { from, to } : { from, to, port: p });
  return { ok: true };
}

// 断边（按下标删——边没有稳定 id，编辑器按下标定位）。
export function disconnectGraphEdge(edges: GraphEdgeVM[], index: number): GraphOpResult {
  if (index < 0 || index >= edges.length) return { ok: false, reason: '边不存在' };
  edges.splice(index, 1);
  return { ok: true };
}

// 节点可用的出边端口：condition 节点 = case id（+ 通用 out/fail）；其它节点 = out（+ fail）。
// fail 端口是 on_error=fail-branch 的错误分支口（Go GraphPortFail，通用端口）。
export function graphNodePorts(node: GraphNodeVM): string[] {
  const ports: string[] = [];
  if (graphNodeType(node) === 'condition') for (const c of node.cases ?? []) if (c.id) ports.push(c.id);
  ports.push(GRAPH_PORT_OUT);
  ports.push(GRAPH_PORT_FAIL);
  return ports;
}

// ── v2 树模型 → v3 图模型迁移（spec §5.9 映射规则的前端镜像）──
//
// 映射：顺序节点 steps[0..n] ⇒ n1..nk + 相邻边；condition ⇒ 一个 condition 节点 +
// cases[then(原 when), default]，原 then/else 子树接到对应端口；parallel ⇒ 拆成并行
// 多出边（parallel 节点本身不落节点）。节点 id 由路径派生（n2_then_0）⇒ 可重放。
//
// 注意：v2 允许 parallel 出现在首位（多根），迁移后会出现多入口——图模型要求入口唯一，
// 该问题由校验清单报出（不在迁移里偷偷改结构）。
interface MigratePort {
  from: string;
  port?: string;
}

function graphNodeFromStep(step: ChainStepVM, id: string): GraphNodeVM {
  const t = stepType(step);
  const n: GraphNodeVM = { id, type: t };
  if (t === 'agent') {
    if (step.agent !== undefined) n.agent = step.agent;
    if (step.instruction !== undefined) n.instruction = step.instruction;
    if (step.skill !== undefined) {
      n.skill = step.skill;
      if (step.skill_version !== undefined) n.skill_version = step.skill_version;
    }
  } else if (t === 'tool') {
    if (step.tool !== undefined) n.tool = step.tool;
    if (step.args !== undefined) n.args = { ...step.args };
  } else if (t === 'condition') {
    // 后端迁移器同口径：有 when 才落 then case（v2 condition 必带 when，缺省是防御）。
    const cases: GraphCaseVM[] = [];
    if (step.when) cases.push({ id: 'then', when: { field: step.when.field, op: step.when.op, value: step.when.value } });
    cases.push({ id: GRAPH_CASE_DEFAULT });
    n.cases = cases;
  } else if (t === 'approval') {
    if (step.prompt !== undefined) n.prompt = step.prompt;
  } else if (t === 'notify') {
    if (step.message !== undefined) n.message = step.message;
  } else if (t === 'execute') {
    if (step.reason !== undefined) n.reason = step.reason;
    if (step.steps !== undefined) n.steps = [...step.steps];
    if (step.rollback !== undefined) n.rollback = step.rollback;
  }
  return n;
}

function migrateSequence(
  steps: ChainStepVM[],
  idFor: (index: number) => string,
  out: { nodes: GraphNodeVM[]; edges: GraphEdgeVM[] },
): { entry: string[]; exits: MigratePort[] } {
  const entry: string[] = [];
  let pending: MigratePort[] = [];
  steps.forEach((step, i) => {
    const id = idFor(i);
    const t = stepType(step);
    // parallel 不落节点：各分支首节点由前驱多出边指向（发散），各分支末节点多出边
    // 指向后继（汇聚）——并行语义由「多条出边」表达。
    if (t === 'parallel') {
      const branches = (step.branches ?? [])
        .map((br, bi) => migrateSequence(br.steps ?? [], (k) => `${id}_branch_${bi + 1}_${k + 1}`, out))
        .filter((br) => br.entry.length > 0);
      if (branches.length === 0) return; // 全空分支 ⇒ 透传（与后端迁移器同口径）
      for (const p of pending) {
        for (const br of branches) {
          for (const e of br.entry) migrateAddEdge(out, p.from, e, p.port);
        }
      }
      pending = branches.flatMap((br) => br.exits);
      if (entry.length === 0) entry.push(...branches.flatMap((br) => br.entry));
      return;
    }
    // 两个分支都空的 condition ⇒ 透传（v2 语义=无条件通过）：图模型里落一个
    // 无出边的 condition 会把链截断（与 v2 的「继续」语义相反）。
    if (t === 'condition' && (step.then ?? []).length === 0 && (step.else ?? []).length === 0) return;
    const node = graphNodeFromStep(step, id);
    out.nodes.push(node);
    if (entry.length === 0) entry.push(id);
    for (const p of pending) migrateAddEdge(out, p.from, id, p.port);
    pending = [];
    if (t === 'condition') {
      const thenSeq = migrateSequence(step.then ?? [], (k) => `${id}_then_${k + 1}`, out);
      const elseSeq = migrateSequence(step.else ?? [], (k) => `${id}_else_${k + 1}`, out);
      for (const e of thenSeq.entry) migrateAddEdge(out, id, e, 'then');
      for (const e of elseSeq.entry) migrateAddEdge(out, id, e, GRAPH_CASE_DEFAULT);
      pending = [...thenSeq.exits, ...elseSeq.exits];
      // 空 else（v2 语义=未命中直通下一步）：default 端口直接挂到下一步
      if (elseSeq.entry.length === 0) pending.push({ from: id, port: GRAPH_CASE_DEFAULT });
    } else {
      pending = [{ from: id }];
    }
  });
  return { entry, exits: pending };
}

// 加边（去重：同一对节点同一端口只留一条——与后端迁移器 addEdge 同口径）。
function migrateAddEdge(out: { nodes: GraphNodeVM[]; edges: GraphEdgeVM[] }, from: string, to: string, port?: string): void {
  if (!from || !to) return;
  if (out.edges.some((e) => e.from === from && e.to === to && (e.port ?? '') === (port ?? ''))) return;
  out.edges.push(port ? { from, to, port } : { from, to });
}

export function migrateTreeToGraph(steps: ChainStepVM[]): { nodes: GraphNodeVM[]; edges: GraphEdgeVM[] } {
  const out: { nodes: GraphNodeVM[]; edges: GraphEdgeVM[] } = { nodes: [], edges: [] };
  migrateSequence(steps ?? [], (i) => `n${i + 1}`, out);
  return out;
}

// ═══════════════ v2 树模型遗留算子（存量模板路径，一行不改）═══════════════

interface StepLoc {
  list: ChainStepVM[];
  index: number;
}

function locate(steps: ChainStepVM[], path: string): StepLoc | null {
  const segs = path.split('/');
  let list = steps;
  let i = 0;
  while (i < segs.length) {
    const idx = Number(segs[i]);
    if (!Number.isInteger(idx)) return null;
    if (i === segs.length - 1) return { list, index: idx };
    const kind = segs[i + 1];
    const step = list[idx];
    if (!step) return null;
    if (kind === 'then' || kind === 'else') {
      list = step[kind] ?? [];
      i += 2;
    } else if (kind === 'branch') {
      const bi = Number(segs[i + 2]);
      if (!Number.isInteger(bi)) return null;
      list = step.branches?.[bi]?.steps ?? [];
      i += 3;
    } else {
      return null;
    }
  }
  return null;
}

export function getStep(steps: ChainStepVM[], path: string): ChainStepVM | null {
  const loc = locate(steps, path);
  return loc ? (loc.list[loc.index] ?? null) : null;
}

export function insertAfter(steps: ChainStepVM[], path: string, node: ChainStepVM): boolean {
  const loc = locate(steps, path);
  if (!loc) return false;
  loc.list.splice(loc.index + 1, 0, node);
  return true;
}

// 向 branch 容器尾追加步骤；branchIdx -1=then、-2=else。
export function appendIntoBranch(steps: ChainStepVM[], path: string, branchIdx: number, node: ChainStepVM): boolean {
  const step = getStep(steps, path);
  if (!step) return false;
  if (branchIdx < 0) {
    const key = branchIdx === -1 ? 'then' : 'else';
    if (!step[key]) step[key] = [];
    step[key]!.push(node);
    return true;
  }
  if (!step.branches?.[branchIdx]) return false;
  step.branches[branchIdx].steps.push(node);
  return true;
}

export function appendBranch(steps: ChainStepVM[], path: string, name?: string): boolean {
  const step = getStep(steps, path);
  if (!step || stepType(step) !== 'parallel') return false;
  if (!step.branches) step.branches = [];
  step.branches.push({ name, steps: [newStep('tool')] });
  return true;
}

export function removeBranch(steps: ChainStepVM[], path: string, branchIdx: number): boolean {
  const step = getStep(steps, path);
  if (!step?.branches?.[branchIdx]) return false;
  step.branches.splice(branchIdx, 1);
  return true;
}

export function removeStep(steps: ChainStepVM[], path: string): boolean {
  const loc = locate(steps, path);
  if (!loc || !loc.list[loc.index]) return false;
  loc.list.splice(loc.index, 1);
  return true;
}

// 原位替换节点（类型切换=该类型出厂值覆写，位置与子路径不漂移）。
export function replaceStep(steps: ChainStepVM[], path: string, node: ChainStepVM): boolean {
  const loc = locate(steps, path);
  if (!loc || loc.index >= loc.list.length) return false;
  loc.list[loc.index] = node;
  return true;
}

// 同层内上下移（delta -1 上移 / +1 下移）。
export function moveStep(steps: ChainStepVM[], path: string, delta: -1 | 1): boolean {
  const loc = locate(steps, path);
  if (!loc) return false;
  const j = loc.index + delta;
  if (j < 0 || j >= loc.list.length) return false;
  [loc.list[loc.index], loc.list[j]] = [loc.list[j], loc.list[loc.index]];
  return true;
}

// 深拷贝（链很小，JSON 往返足够；args 模板值本就是 JSON 可表达的标量）。
export function cloneSteps(steps: ChainStepVM[]): ChainStepVM[] {
  return JSON.parse(JSON.stringify(steps)) as ChainStepVM[];
}
