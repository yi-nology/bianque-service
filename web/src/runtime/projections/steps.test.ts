// 金标准等价性测试（批次五百五十六 P3-b）：钉住「steps 投影实现体搬迁 ⇔ 搬迁前行为」。
//
// 为什么不是「新旧实现对比」：实现体已搬进本目录，旧文件 utils/stepTree.ts 只剩
// 转调壳 ⇒ 「旧实现」不再存在，逐条对比无从谈起。判据改为**冻结输出快照**：
// steps.golden.json 由**搬迁前**的旧实现（utils/stepTree.ts）对下方夹具生成，一次性
// 固化；任何输出差异都判红——这就是「行为等价」在搬迁后的可执行形态。
// ⚠️ 改本文件实现或夹具 ⇒ 快照必须人工复核后更新（差异即回归，不得静默刷新）。
import { describe, expect, it } from 'vitest';
import { stepTree, treeFindIndex, treeContextOf } from './steps';
import golden from './steps.golden.json';
import type { StepView } from '../../types/api';
import type { TimelineItem, WireEvent } from '../../types/domain';

// 乱序给出（seq 2 在前），考实现是否按 seq 排序再建树。
const steps = [
  { id: 2, seq: 2, status: 'succeeded', agent_slug: 'plan', parent_step_id: 1 },
  { id: 1, seq: 1, status: 'succeeded', agent_slug: 'obs', parent_step_id: 0 },
  { id: 3, seq: 3, status: 'succeeded', agent_slug: 'x', parent_step_id: 999 }, // 孤儿：parent 不存在 → 提升为根
  { id: 4, seq: 4, status: 'running', agent_slug: 'act', parent_step_id: 1 }, // running 标记来源
] as unknown as StepView[];

const events = [
  { id: 1, type: 'llm_usage', level: 'info', session_id: 's', occurred_at: '', step_id: 1, payload: { prompt_tokens: 10, completion_tokens: 5, model: 'm' } },
  { id: 2, type: 'reasoning', level: 'info', session_id: 's', occurred_at: '', step_id: 1, payload: { text: '想了一下', agent: 'obs' } },
  { id: 3, type: 'tool_call', level: 'info', session_id: 's', occurred_at: '', step_id: 4, payload: { tool: 'run_shell', args: '{"cmd":"df -h"}', agent: 'act' } },
  { id: 4, type: 'text', level: 'info', session_id: 's', occurred_at: '', step_id: 4, payload: { text: '中间答复', agent: 'act' } },
  { id: 5, type: 'reasoning', level: 'info', session_id: 's', occurred_at: '', step_id: 404, payload: { text: '孤儿观测' } }, // step 404 不存在 → 跳过
] as unknown as WireEvent[];

// treeFindIndex 的 ctx（时间线条目）：非空，考文本索引头部 + 深度优先树序 + 尾报。
const ctx = [
  { kind: 'user-msg', text: '帮我巡检', queued: false, consumed: true, takeover: false, dropped: false, removed: false },
  { kind: 'notice', level: 'info', text: '预算余量 80%', subtle: false },
] as unknown as TimelineItem[];

describe('stepTree 输出等价（对照搬迁前金标准）', () => {
  it('同一输入 ⇒ 与搬迁前快照逐字等价', () => {
    const roots = stepTree(steps, events);
    expect(roots).toEqual(golden.tree);
    expect(JSON.stringify(roots)).toBe(JSON.stringify(golden.tree)); // 键序/undefined 也不漂移
  });
  it('输出确实非平凡：乱序 seq 被排序、孤儿提升为根、观测/用量归附、running 标记', () => {
    const roots = stepTree(steps, events);
    // seq 排序后根序应为 1、3（2 与 4 挂到 1 下）。
    expect(roots.map((r) => r.node.step.id)).toEqual([1, 3]);
    const root1 = roots[0];
    expect(root1.children.map((c) => c.node.step.id)).toEqual([2, 4]);
    expect(root1.node.usage?.prompt).toBe(10);
    expect(root1.node.usage?.calls).toBe(1);
    expect(root1.node.observations.length).toBe(1); // reasoning 归附 step 1
    expect(root1.node.observations[0].type).toBe('thought');
    const child4 = root1.children[1];
    expect(child4.node.running).toBe(true);
    expect(child4.node.observations.length).toBe(2); // tool_call + text，孤儿事件不进任何节点
    expect(roots[1].children.length).toBe(0); // 孤儿 3 自身无子
  });
  it('空输入不炸（边界，非主断言）', () => {
    expect(stepTree([], [])).toEqual([]);
  });
});

describe('treeFindIndex 输出等价（对照搬迁前金标准）', () => {
  it('同一输入 ⇒ 文本索引与快照等价（含非空 ctx 与尾报）', () => {
    const idx = treeFindIndex(ctx, stepTree(steps, events), '尾报');
    expect(idx.texts).toEqual(golden.find.texts);
    expect(idx.ctxCount).toBe(golden.find.ctxCount);
    expect(idx.tailIdx).toBe(golden.find.tailIdx);
    expect([...idx.stepIdx.entries()]).toEqual(golden.find.stepIdx);
  });
  it('索引形态自证非平凡：ctx 在前、深度优先、尾报居末', () => {
    const idx = treeFindIndex(ctx, stepTree(steps, events), '尾报');
    expect(idx.ctxCount).toBe(2);
    expect(idx.texts[0]).toBe('帮我巡检');
    expect(idx.texts[idx.ctxCount]).toContain('obs'); // 深度优先第一个树节点 = step 1
    expect(idx.stepIdx.get(1)).toBe(idx.ctxCount);
    expect(idx.stepIdx.get(4)).toBe(idx.ctxCount + 2); // 先序 walk：1→2→4，4 是树内第 3 个节点
    expect(idx.texts[idx.tailIdx]).toBe('尾报');
  });
  it('无尾报时 tailIdx = -1', () => {
    const idx = treeFindIndex([], stepTree(steps, events));
    expect(idx.tailIdx).toBe(-1);
  });
});

describe('treeContextOf 输出等价（对照搬迁前金标准）', () => {
  it('同一输入 ⇒ 上下文头与快照等价（notice 被过滤，user-msg 保留）', () => {
    expect(treeContextOf(ctx)).toEqual(golden.ctx);
  });
});
