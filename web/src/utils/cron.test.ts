import { describe, expect, it } from 'vitest';

import { describeCron } from './cron';

describe('describeCron', () => {
  it('常见形态翻人话', () => {
    expect(describeCron('0 9 * * *')).toBe('每天 09:00');
    expect(describeCron('30 8 * * 1')).toBe('每周一 08:30');
    expect(describeCron('0 10 * * 0')).toBe('每周日 10:00');
    expect(describeCron('*/20 * * * *')).toBe('每 20 分钟');
    expect(describeCron('0 * * * *')).toBe('每小时整点');
    expect(describeCron('30 * * * *')).toBe('每小时第 30 分');
    expect(describeCron('15 */6 * * *')).toBe('每 6 小时的第 15 分');
    expect(describeCron('0 9 1 * *')).toBe('每月 1 日 09:00');
    // 前导零不补齐的时刻
    expect(describeCron('5 7 * * *')).toBe('每天 07:05');
  });

  it('批618 扩展：工作日/周末/星期列表（无歧义形态）翻人话', () => {
    expect(describeCron('0 9 * * 1-5')).toBe('工作日 09:00'); // 最高频排期形态（模板目录依赖）
    expect(describeCron('0 18 * * 1-5')).toBe('工作日 18:00');
    expect(describeCron('0 10 * * 0,6')).toBe('周末 10:00');
    expect(describeCron('30 9 * * 1,3,5')).toBe('每周一、三、五 09:30');
  });

  it('翻不动的形态返回 null（调用方回落原文标自定义）', () => {
    expect(describeCron('0 9 1,15 * *')).toBeNull(); // 日列表
    expect(describeCron('0,30 9 * * *')).toBeNull(); // 分列表
    expect(describeCron('0 9-18 * * *')).toBeNull(); // 时范围
    expect(describeCron('not a cron')).toBeNull();
    expect(describeCron('')).toBeNull();
  });
});
