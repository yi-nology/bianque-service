// 打字机揭示纯函数单测：速度夹取（下限/上限/线性段）与单帧推进（钳制/封顶/零长度）。
import { describe, expect, it } from 'vitest';
import { MAX_CPS, MIN_CPS, TARGET_SECONDS, advance, typingCps } from './typewriter';

describe('typingCps', () => {
  it('短文本取速度下限（保持人打节奏）', () => {
    expect(typingCps(0)).toBe(MIN_CPS);
    expect(typingCps(30)).toBe(MIN_CPS);
  });

  it('典型篇幅按目标时长线性推导', () => {
    expect(typingCps(MIN_CPS * TARGET_SECONDS)).toBeCloseTo(MIN_CPS, 5);
    expect(typingCps(240)).toBeCloseTo(100, 5); // 240 字 / 2.4s
  });

  it('超长文本封顶（报告不无限拖时）', () => {
    expect(typingCps(4000)).toBe(MAX_CPS);
    expect(typingCps(-5)).toBe(MIN_CPS); // 非法输入不炸
  });
});

describe('advance', () => {
  it('按 cps × 时长匀速推进（钳制窗口内）', () => {
    expect(advance(0, 100, 100, Infinity)).toBeCloseTo(10, 5);
  });

  it('封顶于 limit；limit≤0 直接归零', () => {
    expect(advance(90, 100, 500, 95)).toBe(95);
    expect(advance(3, 100, 500, 0)).toBe(0);
    expect(advance(3, 100, 500, -1)).toBe(0);
  });

  it('负时长不吃步进；超长帧钳到 120ms（标签页切回不瞬移）', () => {
    expect(advance(0, 100, -50, Infinity)).toBe(0);
    expect(advance(0, 100, 10_000, Infinity)).toBeCloseTo(12, 5); // 100 × 0.12s
  });
});
