// buildStepTree 单测：parent_step_id 嵌套 / 孤儿提升为根 / 观测与用量按 step_id 归附。
// treeContextOf 单测：树形视图上下文头的挑选与待响应置顶。
import { describe, expect, it } from 'vitest';
import { buildStepTree, buildTreeFind, treeContextOf } from './stepTree';
import type { ApprovalView, StepView } from '../types/api';
import type { TimelineItem, WireEvent } from '../types/domain';
import type { StepTreeVM } from '../types/domain';

function step(id: number, parent: number, seq: number, agent = 'specialists/diag'): StepView {
  return {
    id, agent_slug: agent, step_type: 'diagnose', status: 'succeeded', error: '', report: '',
    parent_step_id: parent, seq, depth: parent > 0 ? 2 : 1, started_at: '', finished_at: '',
  };
}

function ev(init: Partial<WireEvent> & { id: number; type: string }): WireEvent {
  return { level: 'info', session_id: 's1', occurred_at: '2026-01-01T00:00:00Z', ...init };
}

describe('buildStepTree', () => {
  it('按 parent_step_id 嵌套：诊断父环节挂 4 路并行子环节，观测/用量各自归附', () => {
    const steps = [step(1, 0, 1, 'workflow/fault-diagnosis'), step(2, 1, 1), step(3, 1, 2), step(4, 0, 5)];
    const events: WireEvent[] = [
      ev({ id: 1, type: 'tool_call', step_id: 2, payload: { agent: 's', tool: 'free', args: '' } }),
      ev({ id: 2, type: 'llm_usage', step_id: 3, payload: { agent: 's', prompt_tokens: 500, completion_tokens: 100 } }),
    ];
    const roots = buildStepTree(steps, events);
    expect(roots.map((r) => r.node.step.id)).toEqual([1, 4]); // 孤儿父=0 的 4 号也是根
    const diag = roots[0];
    expect(diag.children.map((c) => c.node.step.id)).toEqual([2, 3]);
    expect(diag.node.observations).toHaveLength(0);
    expect(diag.children[0].node.observations[0].type).toBe('tool-call');
    expect(diag.children[1].node.usage).toEqual({ prompt: 500, completion: 100, calls: 1 });
  });

  it('父环节缺失（详情/事件不一致）的孤儿提升为根，不丢数据', () => {
    const steps = [step(9, 999, 1)]; // 父 999 不存在
    const roots = buildStepTree(steps, []);
    expect(roots).toHaveLength(1);
    expect(roots[0].node.step.id).toBe(9);
  });

  it('steps 按 seq 排序建树；无 step_id 的观测不进树', () => {
    const steps = [step(2, 0, 2), step(1, 0, 1)];
    const events: WireEvent[] = [
      ev({ id: 1, type: 'reasoning', payload: { agent: 'x', text: '无归属' } }),
      ev({ id: 2, type: 'tool_call', step_id: 1, payload: { agent: 'x', tool: 't', args: '' } }),
    ];
    const roots = buildStepTree(steps, events);
    expect(roots.map((r) => r.node.step.id)).toEqual([1, 2]);
    expect(roots[0].node.observations).toHaveLength(1);
    expect(roots[1].node.observations).toHaveLength(0);
  });
});

// ── 树形视图上下文头 ──
describe('treeContextOf', () => {
  const e = (id: number): WireEvent => ({
    id, type: 'user_input', level: 'info', session_id: 's1', occurred_at: '2026-01-01T00:00:00Z', payload: {},
  });
  const user = (id: number): TimelineItem => ({
    kind: 'user-msg', text: `问${id}`, queued: false, consumed: true, takeover: false, dropped: false, removed: false, ev: e(id),
  });
  const intent = (id: number): TimelineItem => ({
    kind: 'intent', target: 'platform/ask-ops', priority: 'p2', source: 'llm', reason: '语义匹配', question: 'q', ev: e(id),
  });
  const appr = (id: number, status: string): TimelineItem => ({
    kind: 'approval',
    // approval 项按 wire 契约不带 ev（assemble 只塞 approval 视图），此处仅取状态
    approval: { approval_id: `a${id}`, request_type: 'approval', status } as unknown as ApprovalView,
  });
  const notice = (id: number): TimelineItem => ({
    kind: 'notice', level: 'info', text: '操作审计：…', subtle: false, ev: e(id),
  });

  it('只挑对话/治理四类并保序；环节与观测类不进上下文', () => {
    const items: TimelineItem[] = [
      user(1),
      intent(2),
      { kind: 'step', node: { step: step(3, 0, 1), running: false, observations: [] } },
      appr(4, 'approved'),
      notice(5),
      { kind: 'spawn', spawnId: 's1', caller: 'a', target: 'b', mode: 'single', detail: 'd', running: false, ev: e(6) },
    ];
    expect(treeContextOf(items).map((i) => i.kind)).toEqual(['user-msg', 'intent', 'approval', 'spawn']);
  });

  it('待响应审批/提问卡提到最前（切视图第一眼就是待办），其余仍按发生序', () => {
    const items: TimelineItem[] = [user(1), appr(2, 'approved'), intent(3), appr(4, 'pending')];
    const out = treeContextOf(items);
    expect(out.map((i) => i.kind)).toEqual(['approval', 'user-msg', 'approval', 'intent']);
    const head = out[0];
    expect(head.kind === 'approval' && head.approval.status).toBe('pending');
  });

  it('无上下文（纯执行会话）返回空数组', () => {
    expect(treeContextOf([{ kind: 'step', node: { step: step(1, 0, 1), running: false, observations: [] } }])).toEqual([]);
  });
});

// 树形 ⌘F 的文本序与锚点序必须同源（漂移=按 Enter 高亮错卡或定位不到）。
describe('buildTreeFind 树形查找文本与锚点', () => {
  const vm = (id: number, children: StepTreeVM[] = []): StepTreeVM => ({
    node: { step: step(id, 0, id, `workflow/a${id}`), running: false, observations: [] },
    children,
  });
  const ctx: TimelineItem[] = [
    { kind: 'user-msg', text: '本机负载高查哪些命令', queued: false, consumed: true, takeover: false, dropped: false, removed: false, ev: { id: 1, type: 'user_input', level: 'info', session_id: 's1', occurred_at: '2026-01-01T00:00:00Z' } },
  ];

  it('顺序=上下文头 → 树深优先 → 尾部报告；stepIdx 指向各自的文本', () => {
    const roots = [vm(1, [vm(2), vm(3)]), vm(4)];
    const fi = buildTreeFind(ctx, roots, '## 处理报告');
    expect(fi.ctxCount).toBe(1);
    expect(fi.stepIdx.get(1)).toBe(1);
    expect(fi.stepIdx.get(2)).toBe(2); // 深优先：父后立刻是子
    expect(fi.stepIdx.get(3)).toBe(3);
    expect(fi.stepIdx.get(4)).toBe(4);
    expect(fi.tailIdx).toBe(5);
    expect(fi.texts).toHaveLength(6);
    expect(fi.texts[0]).toContain('本机负载高查哪些命令');
    expect(fi.texts[5]).toBe('## 处理报告');
    expect(fi.texts[fi.stepIdx.get(1)!]).toContain('workflow/a1');
  });

  it('无报告 tailIdx=-1；空上下文 ctxCount=0', () => {
    const fi = buildTreeFind([], [vm(9)]);
    expect(fi.ctxCount).toBe(0);
    expect(fi.tailIdx).toBe(-1);
    expect(fi.texts).toHaveLength(1);
  });
});
