// buildStepTree：steps[] 按 parent_step_id 建树（控制台"树形"视图数据源）。
// 观测/用量按 step_id 归附到节点；父环节缺失的孤儿提升为根（详情与事件不一致时不丢数据）。
// 纯函数：与 buildTimeline 共用 obsFromEvent/用量解析，两视图语义一致。
import type { StepView } from '../types/api';
import type { ObservationVM, StepNodeVM, StepTreeVM, UsageDigest, WireEvent } from '../types/domain';
import { obsFromEvent, usageDigestFromEvent } from './timeline';

export function buildStepTree(steps: StepView[], events: WireEvent[]): StepTreeVM[] {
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

export function treeIsEmpty(roots: StepTreeVM[]): boolean {
  return roots.length === 0;
}
