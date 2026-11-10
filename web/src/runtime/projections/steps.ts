// 环节树投影（批次五百五十六 P3-b）。
//
// 本文件承 utils/stepTree.ts 的 buildStepTree / buildTreeFind / treeContextOf
// 实现体（**搬移，非重写**——下方函数体逐字来自旧文件，只有 import 路径与对外
// 投影名（stepTree/treeFindIndex）变化；旧模块 utils/stepTree.ts 保留同名转调壳，
// 调用点零改动）。
//
// 按 parent_step_id 建树，观测/用量按 step_id 归附，父环节缺失的孤儿提升为根
// （详情与事件不一致时不丢数据）。
//
// 本文件同时承载树视图的文本索引（treeFindIndex）——它与树结构同源，拆到两处
// 会让「渲染序」与「查找序」漂移（按 Enter 高亮错卡）。
import type { StepView } from '../../types/api';
import type { StepNodeVM, StepTreeVM, TimelineItem, WireEvent } from '../../types/domain';
import { findTextOf } from './findText';
import { obsFromEvent, usageDigestFromEvent } from './mappers';

// 树形视图 ⌘F 的文本源与锚点（与渲染严格同序）：上下文头 → 树深优先 → 尾部报告。
// EventTimeline 拿 texts 做匹配、拿 idx 写 data-find——两边同源于这一个函数，索引
// 不会与渲染漂移（漂移=按 Enter 高亮错卡或根本定位不到）。
export interface TreeFindIndex {
  texts: string[];
  ctxCount: number; // 前 ctxCount 条是上下文头
  stepIdx: Map<number, number>; // step_id → 文本序（深度优先）
  tailIdx: number; // 尾部报告序；无报告 = -1
}

export function treeFindIndex(
  ctx: TimelineItem[],
  roots: StepTreeVM[],
  tailText?: string,
): TreeFindIndex {
  const texts: string[] = [];
  ctx.forEach((it) => texts.push(findTextOf(it)));
  const ctxCount = texts.length;
  const stepIdx = new Map<number, number>();
  const walk = (nodes: StepTreeVM[]): void => {
    for (const n of nodes) {
      stepIdx.set(n.node.step.id, texts.length);
      texts.push(findTextOf({ kind: 'step', node: n.node }));
      walk(n.children);
    }
  };
  walk(roots);
  const tailIdx = tailText !== undefined ? (texts.push(tailText), texts.length - 1) : -1;
  return { texts, ctxCount, stepIdx, tailIdx };
}

// 树形视图上下文头：树只画环节拓扑，切过去却得先看见「问了什么、谁批准过、卡在哪」——
// 旧形态整屏只剩一张环节卡+终报，sess-1009 一问一答看不出问题是什么。挑时间线条目里的
// 对话/治理四类按发生序保留；待响应（pending）审批与提问卡提到最前，切视图第一眼即待办。
const TREE_CONTEXT_KINDS: ReadonlySet<TimelineItem['kind']> = new Set([
  'user-msg',
  'intent',
  'approval',
  'spawn',
]);

export function treeContextOf(items: TimelineItem[]): TimelineItem[] {
  const picked = items.filter((i) => TREE_CONTEXT_KINDS.has(i.kind));
  const isPending = (i: TimelineItem) => i.kind === 'approval' && i.approval.status === 'pending';
  const pending = picked.filter(isPending);
  if (pending.length === 0) return picked;
  return [...pending, ...picked.filter((i) => !isPending(i))];
}

export function stepTree(steps: StepView[], events: WireEvent[]): StepTreeVM[] {
  const sorted = [...steps].sort((a, b) => a.seq - b.seq || a.id - b.id);

  const nodeByStepId = new Map<number, StepNodeVM>();
  for (const s of sorted) {
    nodeByStepId.set(s.id, {
      step: s,
      running: s.status === 'running' || s.status === 'created',
      observations: [],
    });
  }

  for (const ev of [...events].sort((a, b) => a.id - b.id)) {
    const sid = ev.step_id;
    const node = sid !== undefined ? nodeByStepId.get(sid) : undefined;
    if (!node) continue; // 树视图只呈现结构化归属；孤儿观测由流式视图的弱化行兜底
    if (ev.type === 'llm_usage') {
      node.usage = usageDigestFromEvent(node.usage, ev);
      continue;
    }
    const obs = obsFromEvent(ev);
    if (obs) node.observations.push(obs);
  }

  const byId = new Map<number, StepTreeVM>();
  for (const s of sorted) {
    byId.set(s.id, { node: nodeByStepId.get(s.id)!, children: [] });
  }
  const roots: StepTreeVM[] = [];
  for (const s of sorted) {
    const vm = byId.get(s.id)!;
    const parent = s.parent_step_id > 0 ? byId.get(s.parent_step_id) : undefined;
    if (parent && parent !== vm) parent.children.push(vm);
    else roots.push(vm);
  }
  return roots;
}
