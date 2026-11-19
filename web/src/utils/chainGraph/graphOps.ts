// ── 图模型编辑算子（v3）+ 树模型遗留算子（v2）──
//
// 分片说明（spec §5.10：treeOps.ts → graphOps.ts）：
//   - 【图算子】v3 图模型：增删节点 / 连边 / 断边 / 环检测预判 / 改 id 同步边 / 上游集合；
//   - 【树算子】v2 树模型遗留：路径寻址与树编辑（存量模板在迁移完成前仍走这条路，
//     一行不改地保留——两套模型并存期，v2 路径不许退化）。
//
// 纪律：图算子全部是**纯函数 + 原地改传入数组**（调用方负责 clone → mutate → set），
// 与既有树算子同款；返回 {ok, reason} 的操作失败时不改数据（半截写入比拒绝更坏）。
import { newStep } from './template';
import { GRAPH_CASE_DEFAULT, GRAPH_PORT_FAIL, GRAPH_PORT_OUT, graphNodeType, stepType } from './types';
import type { ChainStepVM, GraphEdgeVM, GraphNodeVM } from './types';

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

// renameGraphCase 改 condition 节点的 case id（**同步改边的端口**）。
//
// ⭐ 为什么必须联动（批次四百三十六）：condition 的分支表达在**边上**（edge.port
// 指向 case id）⇒ 改 case id 而不同步边 ⇒ 边的端口指向不存在的 case ⇒
// 服务端校验报「出边端口 %q 未命中任何 case」⇒ **用户改个名字就存不进去**
// （「改不动」比「改错」更难察觉：红字指向端口，用户看不出是自己刚改的名字）。
//
// ⭐ 与 renameGraphNode 同款纪律：改 id 时**连带改所有引用点**，不留给用户手工对齐。
export function renameGraphCase(
  nodes: GraphNodeVM[],
  edges: GraphEdgeVM[],
  nodeId: string,
  oldCaseId: string,
  newCaseId: string,
): GraphOpResult {
  if (!newCaseId) return { ok: false, reason: '分支 id 不能为空' };
  if (oldCaseId === newCaseId) return { ok: true };
  const node = nodes.find((n) => n.id === nodeId);
  if (!node) return { ok: false, reason: `节点 ${nodeId} 不存在` };
  const cases = node.cases ?? [];
  if (!cases.some((c) => c.id === oldCaseId)) return { ok: false, reason: `分支 ${oldCaseId} 不存在` };
  if (cases.some((c) => c.id === newCaseId)) return { ok: false, reason: `分支 id ${newCaseId} 已存在` };
  for (const c of cases) {
    if (c.id === oldCaseId) c.id = newCaseId;
  }
  // 边的端口同步（只改本节点的出边端口——别的节点的同名字段不是 case 引用）。
  for (const e of edges) {
    if (e.from === nodeId && e.port === oldCaseId) e.port = newCaseId;
  }
  return { ok: true };
}

// removeGraphCase 删 condition 节点的某个 case（**连带摘掉指向它的边**）。
//
// ⭐ 为什么必须摘边：留着指向已删 case 的边 ⇒ 端口悬空 ⇒ 保存被服务端拒（同上）。
// 与 removeGraphNode「连带摘出入边」同款纪律。
export function removeGraphCase(
  nodes: GraphNodeVM[],
  edges: GraphEdgeVM[],
  nodeId: string,
  caseId: string,
): GraphOpResult {
  const node = nodes.find((n) => n.id === nodeId);
  if (!node) return { ok: false, reason: `节点 ${nodeId} 不存在` };
  const cases = node.cases ?? [];
  if (!cases.some((c) => c.id === caseId)) return { ok: false, reason: `分支 ${caseId} 不存在` };
  // ⚠️ default case 不允许删（服务端要求必有 default）——失败即不改数据。
  if (caseId === GRAPH_CASE_DEFAULT) {
    return { ok: false, reason: 'default 分支不可删除（服务端要求必有兜底分支）' };
  }
  node.cases = cases.filter((c) => c.id !== caseId);
  for (let i = edges.length - 1; i >= 0; i--) {
    if (edges[i].from === nodeId && edges[i].port === caseId) edges.splice(i, 1);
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

// 边重连：改这条边的**终点**（源与端口不动）——选错目标时改接，不必删了重连。
//
// 防环判据与连边同款，但要先「摘掉这条边再判」：边本身在图里，
// 直接拿原图判会把「自己」当成通路（改接到自己下游＝自己到自己，成环）。
// 判据 = 摘边后 from→newTo 是否成环（newTo 已是 from 的上游 ⇒ 闭环）。
export function reconnectGraphEdge(
  nodes: GraphNodeVM[],
  edges: GraphEdgeVM[],
  index: number,
  newTo: string,
): GraphOpResult {
  if (index < 0 || index >= edges.length) return { ok: false, reason: '边不存在' };
  const edge = edges[index];
  if (!newTo) return { ok: false, reason: '目标节点不能为空' };
  if (!nodes.some((n) => n.id === newTo)) return { ok: false, reason: `目标节点 ${newTo} 不存在` };
  if (edge.from === newTo) return { ok: false, reason: '不能连到自身（自环）' };
  // 摘边后的图：判环不能把这条边自己算进去
  const rest = edges.filter((_, i) => i !== index);
  if (wouldCreateCycle(nodes, rest, edge.from, newTo))
    return { ok: false, reason: `会形成环：${newTo} 已是 ${edge.from} 的上游（链不接受回边）` };
  const port = edge.port || GRAPH_PORT_OUT;
  // 重复边：同源同端口已有一条指向 newTo 的边 ⇒ 拒（两条同语义边会让执行面二义）
  if (rest.some((e) => e.from === edge.from && e.to === newTo && (e.port || GRAPH_PORT_OUT) === port))
    return { ok: false, reason: '已存在同样的一条边' };
  edge.to = newTo;
  return { ok: true };
}

// 边重连的候选终点（面板下拉用）：排除源节点自身。
// **不预过滤会成环的目标**——成环的拒绝发生在提交时（带原因文案提示），
// 提前藏起来只会让用户以为「那个节点不能连」而不知道原因。
export function reconnectCandidates(nodes: GraphNodeVM[], edges: GraphEdgeVM[], index: number): string[] {
  const edge = edges[index];
  if (!edge) return [];
  return nodes
    .map((n) => n.id)
    .filter((id) => id !== edge.from)
    .sort();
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
// ── v2 树 → v3 图 的迁移**不在前端实现** ──
// 迁移规则单源在服务端（internal/agents.MigrateChainToGraph + /api/v1/chains/migrate）：
// 前端曾经在这里复刻过一份映射，两份规则必然漂——迁移规则漂的后果是「用户改了一版
// 图、引擎跑的是另一版语义」，且极难发现（界面看着对，跑起来不是那回事）。
// 现改为：编辑器调端点拿回 v3 YAML，再按同一份 YAML 解析器落到画布。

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
