// 总览展示工具单测（批次一百五十八）：同环比差值/时长人读/CSV 转义。
// @vitest-environment jsdom
import { describe, expect, it } from 'vitest';
import { downloadCSV, fmtDurMin, pctDelta, toCSV } from './overview';

describe('pctDelta 同环比', () => {
  it('常规百分比与方向', () => {
    expect(pctDelta(150, 100)).toBeCloseTo(50);
    expect(pctDelta(50, 100)).toBeCloseTo(-50);
  });
  it('零基线/非数值返回 null（无可比）', () => {
    expect(pctDelta(10, 0)).toBeNull();
    expect(pctDelta(Number.NaN, 10)).toBeNull();
  });
  it('负基线取绝对值口径', () => {
    expect(pctDelta(-50, -100)).toBeCloseTo(50); // 亏损收窄一半 = +50%（改善方向为正）
  });
});

describe('fmtDurMin 时长人读', () => {
  it('分钟档与小时档', () => {
    expect(fmtDurMin(42)).toBe('42 分');
    expect(fmtDurMin(126)).toBe('2.1 小时');
  });
  it('非正值显示占位', () => {
    expect(fmtDurMin(0)).toBe('—');
    expect(fmtDurMin(-5)).toBe('—');
  });
});

describe('toCSV / downloadCSV', () => {
  it('RFC 4180 转义：逗号/引号/换行', () => {
    const csv = toCSV(['名', '值'], [['a,b', 'he said "hi"'], ['x', 'line1\nline2']]);
    expect(csv).toBe('名,值\r\n"a,b","he said ""hi"""\r\nx,"line1\nline2"');
  });
  it('downloadCSV 走 blob 链路不抛（jsdom DOM 契约）', () => {
    expect(() => downloadCSV('t.csv', 'a,b')).not.toThrow();
  });
});
