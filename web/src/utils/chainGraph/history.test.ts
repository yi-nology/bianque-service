// 撤销/重做历史栈单测（快照式）。
//
// 判据纪律：每条规则都要有「会红」的用例——栈语义/上限/合并窗口任一处改坏，
// 对应用例必须变红（见交付报告的变异自查）。
import { describe, expect, it } from 'vitest';
import {
  HISTORY_LIMIT,
  createHistory,
  historyCanRedo,
  historyCanUndo,
  pushHistory,
  redoHistory,
  undoHistory,
} from './index';
import type { ChainSpecVM } from './index';

const spec = (name: string): ChainSpecVM => ({
  slug: 'workflow/custom/x',
  name,
  description: '',
  version: 3,
  nodes: [{ id: 'n1', type: 'agent', agent: 'a', instruction: name }],
  edges: [],
});

describe('撤销/重做历史栈', () => {
  it('提交一次编辑后可撤销回原状态，再重做回来', () => {
    let h = createHistory(spec('v0'));
    expect(historyCanUndo(h)).toBe(false);
    expect(historyCanRedo(h)).toBe(false);
    h = pushHistory(h, spec('v1'));
    expect(h.current.name).toBe('v1');
    expect(historyCanUndo(h)).toBe(true);
    const u = undoHistory(h);
    expect(u.current.name).toBe('v0');
    expect(historyCanRedo(u)).toBe(true);
    const r = redoHistory(u);
    expect(r.current.name).toBe('v1');
    expect(historyCanRedo(r)).toBe(false);
  });

  it('空栈上撤销/重做是恒等（不抛、不改数据）', () => {
    const h = createHistory(spec('v0'));
    expect(undoHistory(h)).toBe(h);
    expect(redoHistory(h)).toBe(h);
  });

  it('撤销后另起编辑会清空重做分支（常规编辑器语义）', () => {
    let h = createHistory(spec('v0'));
    h = pushHistory(h, spec('v1'));
    h = undoHistory(h);
    expect(historyCanRedo(h)).toBe(true);
    h = pushHistory(h, spec('v2'));
    expect(historyCanRedo(h)).toBe(false);
    expect(h.current.name).toBe('v2');
  });

  it('栈上限 50：超出后丢最老的一步，且 current 不受影响', () => {
    let h = createHistory(spec('v0'));
    for (let i = 1; i <= HISTORY_LIMIT + 10; i++) h = pushHistory(h, spec(`v${i}`));
    expect(h.past.length).toBe(HISTORY_LIMIT);
    expect(h.current.name).toBe(`v${HISTORY_LIMIT + 10}`);
    // 连续撤销到空：最早被丢掉的那几步已经不可达（栈底快照是 v10）
    let u = h;
    while (historyCanUndo(u)) u = undoHistory(u);
    expect(u.current.name).toBe('v10');
  });

  it('合并：同键且在时间窗内的连续编辑合成一次撤销（退回整段编辑前）', () => {
    let h = createHistory(spec('v0'));
    h = pushHistory(h, spec('v1'), { coalesceKey: 'node:n1:instruction', now: 1000 });
    h = pushHistory(h, spec('v2'), { coalesceKey: 'node:n1:instruction', now: 1200 });
    h = pushHistory(h, spec('v3'), { coalesceKey: 'node:n1:instruction', now: 1400 });
    expect(h.past.length).toBe(1);
    const u = undoHistory(h);
    expect(u.current.name).toBe('v0'); // 一次撤销退回整段打字之前
  });

  it('合并：不同键不合并（两处属性各自成一步）', () => {
    let h = createHistory(spec('v0'));
    h = pushHistory(h, spec('v1'), { coalesceKey: 'node:n1:instruction', now: 1000 });
    h = pushHistory(h, spec('v2'), { coalesceKey: 'node:n1:message', now: 1100 });
    expect(h.past.length).toBe(2);
    const u = undoHistory(h);
    expect(u.current.name).toBe('v1');
  });

  it('合并：同键但超出时间窗（停手后继续）⇒ 独立成一步', () => {
    let h = createHistory(spec('v0'));
    h = pushHistory(h, spec('v1'), { coalesceKey: 'node:n1:instruction', now: 1000 });
    h = pushHistory(h, spec('v2'), { coalesceKey: 'node:n1:instruction', now: 1000 + 5000 });
    expect(h.past.length).toBe(2);
    const u = undoHistory(h);
    expect(u.current.name).toBe('v1');
  });

  it('结构性编辑（无 coalesceKey）永远独立成步', () => {
    let h = createHistory(spec('v0'));
    h = pushHistory(h, spec('v1'));
    h = pushHistory(h, spec('v2'));
    expect(h.past.length).toBe(2);
  });
});
