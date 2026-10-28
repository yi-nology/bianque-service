// 行级差异判据（批次四百五十五）。
//
// ⭐ 主判据是**性质**不是行数：diff 的 equal+add 行拼起来必须**逐字等于新文本**
// （reconstructNew）。这比「断言行数对」强得多——后者在「删多行/加少行」等
// 形态下会假绿。
// @vitest-environment jsdom
import { describe, expect, it } from 'vitest';
import { DIFF_MAX_LINES, diffLines, reconstructNew } from './diffLines';

describe('diffLines', () => {
  it('相同文本 ⇒ 全等行、无增删', () => {
    const r = diffLines('a\nb\nc\n', 'a\nb\nc\n');
    expect(r.added).toBe(0);
    expect(r.removed).toBe(0);
    expect(r.lines.every((l) => l.type === 'equal')).toBe(true);
  });

  it('中间插入一行 ⇒ 只增不删，且可还原新文本', () => {
    const oldT = 'a\nb\nc\n';
    const newT = 'a\nb\nX\nc\n';
    const r = diffLines(oldT, newT);
    expect(r.added).toBe(1);
    expect(r.removed).toBe(0);
    expect(reconstructNew(r.lines)).toBe(newT.replace(/\n$/, ''));
  });

  it('删除一行 ⇒ 只删不增，且可还原新文本', () => {
    const oldT = 'a\nb\nc\n';
    const newT = 'a\nc\n';
    const r = diffLines(oldT, newT);
    expect(r.added).toBe(0);
    expect(r.removed).toBe(1);
    expect(reconstructNew(r.lines)).toBe(newT.replace(/\n$/, ''));
  });

  it('修改一行 ⇒ 一删一增', () => {
    const r = diffLines('a\nb\nc\n', 'a\nB\nc\n');
    expect(r.added).toBe(1);
    expect(r.removed).toBe(1);
  });

  it('可还原性质：随机若干组合下 equal+add 恒等于新文本', () => {
    const cases: [string, string][] = [
      ['a\nb\n', 'a\nb\n'],
      ['', 'x\n'],
      ['x\n', ''],
      ['1\n2\n3\n4\n5\n', '1\n2\nX\n4\n5\n6\n'],
      ['l1\nl2\nl3\n', 'l1\nl3\n'],
      ['same\n', 'same\nmore\n'],
    ];
    for (const [o, n] of cases) {
      const r = diffLines(o, n);
      expect(reconstructNew(r.lines)).toBe(n.replace(/\n$/, ''));
    }
  });

  it('CRLF 与 LF 视作同内容（不产生虚假差异）', () => {
    const r = diffLines('a\r\nb\r\n', 'a\nb\n');
    expect(r.added).toBe(0);
    expect(r.removed).toBe(0);
  });

  it('超阈值降级为整块替换并显式标记', () => {
    // ⚠️ 必须让**中段**真的超阈值：若两侧只是尾部多一行，公共前后缀裁剪会把
    // 中段缩到 1 行 ⇒ 不触发降级（那是对的行为，不是缺陷）。
    const oldT = Array.from({ length: DIFF_MAX_LINES + 10 }, (_, i) => `a${i}`).join('\n');
    const newT = Array.from({ length: DIFF_MAX_LINES + 10 }, (_, i) => `b${i}`).join('\n');
    const r = diffLines(oldT, newT);
    expect(r.degraded).toBe(true);
    expect(r.removed).toBeGreaterThan(0);
    expect(r.added).toBeGreaterThan(0);
  });

  it('尾部单行差异经前后缀裁剪后**不**降级（裁剪是有效优化）', () => {
    const big = Array.from({ length: DIFF_MAX_LINES + 10 }, (_, i) => `line${i}`).join('\n');
    const r = diffLines(big, big + '\nextra');
    expect(r.degraded).toBe(false);
    expect(r.added).toBe(1);
    expect(r.removed).toBe(0);
  });

  it('未超阈值不降级', () => {
    const r = diffLines('a\nb\n', 'a\nc\n');
    expect(r.degraded).toBe(false);
  });
});
