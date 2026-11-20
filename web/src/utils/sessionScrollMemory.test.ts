// 会话滚动记忆纯函数测试（批次六百三十九，ZCode chatSessionScrollMemory 对标）：
// 记录/取回/FIFO 上限/清零。DOM 接线（scroll 事件直写、恢复触发判据）在组件面，
// jsdom 的 scrollTop 赋值不派发 scroll 事件——组件级验证留给人工走查（CDP 配方）。
import { beforeEach, describe, expect, it } from 'vitest';
import { clearScrollMemory, noteScroll, recallScroll } from './sessionScrollMemory';

describe('sessionScrollMemory', () => {
  beforeEach(() => clearScrollMemory());

  it('记录与取回：noteScroll 写入，recallScroll 读回', () => {
    noteScroll('s1', 1234);
    expect(recallScroll('s1')).toBe(1234);
    expect(recallScroll('s-none')).toBeUndefined();
  });

  it('非法输入不写入：空 sid / 非有限数值', () => {
    noteScroll('', 100);
    noteScroll('s1', NaN);
    noteScroll('s1', Infinity);
    expect(recallScroll('s1')).toBeUndefined();
  });

  it('FIFO 上限 16：超限丢最旧', () => {
    for (let i = 0; i < 20; i++) noteScroll(`s${i}`, i * 10);
    expect(recallScroll('s0')).toBeUndefined(); // 最旧被裁
    expect(recallScroll('s19')).toBe(190); // 最新保留
    let kept = 0;
    for (let i = 0; i < 20; i++) if (recallScroll(`s${i}`) !== undefined) kept++;
    expect(kept).toBe(16);
  });

  it('覆盖写：同会话重复记录取最新值', () => {
    noteScroll('s1', 100);
    noteScroll('s1', 555);
    expect(recallScroll('s1')).toBe(555);
  });
});
