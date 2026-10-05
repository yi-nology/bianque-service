// fmtRelative 单测（批次一百五十二）：总览最近会话行的相对时间语义。
import { describe, expect, it } from 'vitest';
import { fmtRelative } from './datetime';

const NOW = new Date('2026-10-05T15:00:00+08:00').getTime();
const iso = (s: string) => new Date(s).toISOString();
const ago = (ms: number) => new Date(NOW - ms).toISOString();

describe('fmtRelative', () => {
  it('阶梯：刚刚/分/小时/天', () => {
    expect(fmtRelative(ago(10_000), NOW)).toBe('刚刚');
    expect(fmtRelative(ago(5 * 60_000), NOW)).toBe('5 分前');
    expect(fmtRelative(ago(3 * 3_600_000), NOW)).toBe('3 小时前');
    expect(fmtRelative(ago(2 * 86_400_000), NOW)).toBe('2 天前');
  });
  it('越过 7 天回退 MM-DD；未来/空/脏值守卫', () => {
    expect(fmtRelative(ago(8 * 86_400_000), NOW)).toBe('09-27');
    expect(fmtRelative(iso('2026-10-05T15:30:00+08:00'), NOW)).toBe('刚刚'); // 未来=时钟漂移按刚刚
    expect(fmtRelative('', NOW)).toBe('');
    expect(fmtRelative('not-a-time', NOW)).toBe('');
    expect(fmtRelative(undefined, NOW, '-')).toBe('-');
  });
});
