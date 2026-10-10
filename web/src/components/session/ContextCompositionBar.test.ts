// 构成条压力读数解析单测（批次二百九十一，readingOf 纯函数面）：新四字段解析/
// 旧事件（无压力字段）null 回落/非法字段防御。
import { describe, expect, it } from 'vitest';
import { readingOf } from './ContextCompositionBar';

describe('readingOf', () => {
  it('带压力四字段的新事件全解析', () => {
    const r = readingOf({
      segs: { soul: 100, query: 50.7, tools: 20 },
      pressure_tokens: 96000,
      window_tokens: 128000,
      window_pct: 0.75,
      pressure_baseline: 'usage',
    });
    expect(r).not.toBeNull();
    expect(r!.segs).toEqual({ soul: 100, query: 50, tools: 20 }); // 取整
    expect(r!.pressure).toEqual({ tokens: 96000, window: 128000, pct: 0.75, baseline: 'usage' });
  });

  it('旧事件（无压力字段）pressure=null 零漂移', () => {
    const r = readingOf({ segs: { soul: 10 } });
    expect(r!.pressure).toBeNull();
    expect(r!.segs).toEqual({ soul: 10 });
  });

  it('非法/残缺压力字段防御性回落 null', () => {
    expect(readingOf({ segs: { a: 1 }, pressure_tokens: 'x', window_tokens: 100, window_pct: 0.5 })!.pressure).toBeNull();
    expect(readingOf({ segs: { a: 1 }, pressure_tokens: 5, window_tokens: 0, window_pct: 0.5 })!.pressure).toBeNull();
    expect(readingOf({ segs: { a: 1 }, pressure_tokens: 5, window_tokens: 100 })!.pressure).toBeNull();
    // baseline 非字符串回落 estimated
    const r = readingOf({ segs: { a: 1 }, pressure_tokens: 5, window_tokens: 100, window_pct: 0.05, pressure_baseline: 42 });
    expect(r!.pressure!.baseline).toBe('estimated');
  });

  it('无 segs 载荷返回 null', () => {
    expect(readingOf({})).toBeNull();
    expect(readingOf(undefined)).toBeNull();
  });
});
