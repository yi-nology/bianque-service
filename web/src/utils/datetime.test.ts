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

// fmtRelativeFuture（批616）：定时任务卡「下次运行」的未来相对时间语义——≤30 天内相对，
// 之外/已过期/脏时间回退空串（调用方兜底绝对时间），不显形误导。
import { fmtRelativeFuture } from './datetime';

const ahead = (ms: number) => new Date(NOW + ms).toISOString();

describe('fmtRelativeFuture', () => {
  it('阶梯：1 分钟内/分钟/小时/天', () => {
    expect(fmtRelativeFuture(ahead(30_000), NOW)).toBe('1 分钟内');
    expect(fmtRelativeFuture(ahead(5 * 60_000), NOW)).toBe('5 分钟后');
    expect(fmtRelativeFuture(ahead(3 * 3_600_000), NOW)).toBe('3 小时后');
    expect(fmtRelativeFuture(ahead(2 * 86_400_000), NOW)).toBe('2 天后');
  });
  it('≤30 天边界；过期/脏/空回退空串', () => {
    expect(fmtRelativeFuture(ahead(30 * 86_400_000), NOW)).toBe('30 天后');
    expect(fmtRelativeFuture(ahead(31 * 86_400_000), NOW)).toBe('');
    expect(fmtRelativeFuture(ago(60_000), NOW)).toBe('');
    expect(fmtRelativeFuture('not-a-time', NOW)).toBe('');
    expect(fmtRelativeFuture('', NOW)).toBe('');
  });
});
