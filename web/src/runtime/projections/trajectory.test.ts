// 金标准等价性测试（批次五百五十六 P3-b task-4c1）：钉住「execTimeline 投影实现体搬迁
// ⇔ 搬迁前行为」。
//
// 为什么不是「新旧实现对比」：实现体已搬进本目录，旧壳 utils/execTimeline.ts 已于
// 批次 592 删除 ⇒ 「旧实现」不再存在，逐条对比无从谈起。判据改为**冻结输出快照**：
// trajectory.golden.json 由**搬迁前**的旧实现（utils/execTimeline.ts 的 buildExecTimeline
// 对下方夹具）生成，一次性固化；任何输出差异都判红——这就是「行为等价」在搬迁后的
// 可执行形态。
// ⚠️ 改本文件实现或夹具 ⇒ 快照必须人工复核后更新（差异即回归，不得静默刷新）。
// ⚠️ 快照 time 字段是**本地时区** HH:MM 字面（旧实现 toTimeString 语义，与
// utils/execTimeline.test.ts 既有 '14:00' 断言同口径）——跨时区机器上跑会红，属既有语义。
import { describe, expect, it } from 'vitest';
import { execTimeline, fmtDur } from './trajectory';
import golden from './trajectory.golden.json';

// 乱序给出（seq 2 在前），考实现是否按 seq 排序；覆盖 depth 子步骤前缀/失败态+error/
// 缺时刻步骤（照常入列、time 缺省）。
const steps = [
  { id: 5, seq: 2, status: 'failed', step_type: 'execute', agent_slug: 'act', depth: 1, started_at: '2026-01-01T00:00:06Z', finished_at: '2026-01-01T00:00:09Z', error: 'exit 1: disk full' },
  { id: 3, seq: 1, status: 'succeeded', step_type: 'readonly', agent_slug: 'obs', depth: 0, started_at: '2026-01-01T00:00:00Z', finished_at: '2026-01-01T00:00:05Z' },
  { id: 7, seq: 3, status: 'waiting_approval', step_type: 'approval', agent_slug: 'plan', depth: 0, started_at: '', finished_at: null },
];

describe('execTimeline 输出等价（对照搬迁前金标准）', () => {
  it('同一输入 ⇒ 与搬迁前快照逐字等价', () => {
    const spec = execTimeline(steps);
    expect(spec).toEqual(golden.spec);
    expect(JSON.stringify(spec)).toBe(JSON.stringify(golden.spec)); // 键序/undefined 也不漂移
  });
  it('输出确实非平凡：seq 排序成图 + 状态映射 + 子步骤前缀 + 耗时/error 入 desc', () => {
    const spec = execTimeline(steps);
    expect(spec?.kind).toBe('timeline');
    if (spec?.kind !== 'timeline') throw new Error('应成 timeline 图'); // 联合类型收窄
    expect(spec.events.map((e) => e.label)).toEqual(['obs', '└ act', 'plan']); // seq 乱序被排序
    expect(spec.events[0].status).toBe('ok'); // succeeded → ok
    expect(spec.events[0].desc).toBe('只读采集 · 耗时 5s');
    expect(spec.events[1].status).toBe('down'); // failed → down
    expect(spec.events[1].desc).toContain('exit 1: disk full');
    expect(spec.events[2].status).toBe('warn'); // waiting_approval → warn
    expect(spec.events[2].time).toBeUndefined(); // 缺时刻：time 缺省、照常入列
  });
  it('fmtDur 等价快照且非平凡（秒/分/时三档 + 负/NaN 防空）', () => {
    expect([0, 59000, 184000, 3720000, -1, NaN].map(fmtDur)).toEqual(golden.fmtDur);
    expect(fmtDur(3720000)).toBe('1h02m');
    expect(fmtDur(-1)).toBe('');
  });
  it('不足 2 步不成图（边界，非主断言）', () => {
    expect(execTimeline(undefined)).toBeNull();
    expect(execTimeline([steps[0]])).toBeNull();
  });
});
