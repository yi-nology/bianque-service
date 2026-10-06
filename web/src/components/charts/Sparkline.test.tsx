// Sparkline 迷你趋势线组件测试（jsdom）：形态线/末点/空序列占位（批次一百六十六）。
// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, render } from '@testing-library/react';
import { Sparkline } from './Sparkline';

describe('Sparkline', () => {
  afterEach(() => cleanup());

  it('多点序列渲染面积+折线+末点圆点', () => {
    const { container } = render(<Sparkline points={[1, 3, 2, 5, 4]} />);
    expect(container.querySelector('svg.bq-spark')).toBeTruthy();
    expect(container.querySelectorAll('path').length).toBe(2); // 面积 + 折线
    expect(container.querySelector('circle')).toBeTruthy();
  });

  it('空序列渲染占位平线不炸', () => {
    const { container } = render(<Sparkline points={[]} />);
    expect(container.querySelector('svg.bq-spark')).toBeTruthy();
    expect(container.querySelector('circle')).toBeTruthy(); // 占位末点
  });

  it('全等值序列（含全零）走中位平线', () => {
    const { container } = render(<Sparkline points={[0, 0, 0, 0]} />);
    const d = container.querySelector('path.bq-spark-line')?.getAttribute('d') ?? '';
    // 平线：d 属性所有坐标对的 y 分量相同（M/L x y 交替）
    const nums = (d.match(/-?[\d.]+/g) ?? []).map(Number);
    const ys = nums.filter((_, i) => i % 2 === 1);
    expect(ys.length).toBeGreaterThan(1);
    expect(new Set(ys).size).toBe(1);
  });
});
