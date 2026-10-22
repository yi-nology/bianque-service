// ContextWindowRing 组件测试（jsdom）：octop ContextWindowRing 形态的上下文窗口环。
//
// 判据钉三件事（都是**决策点**，不是辅助函数）：
//  ① 有压力读数 ⇒ 渲染 32px 环 + 中心百分比（aria-valuenow = 占用百分比）；
//  ② **无压力读数 ⇒ 不渲染**（没跑过环节 / 旧会话 / 压力面关闭）——空环是噪声，
//     这条是最容易被「先渲染再隐藏」的实现漏掉的；
//  ③ 百分比取自 pressure.pct（窗口占比），**不是**段位构成之和——两者不是一回事。
// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { cleanup, render } from '@testing-library/react';
import { ContextWindowRing } from './ContextWindowRing';
import { useSessionStore } from '../../store/sessionStore';
import type { WireEvent } from '../../types/domain';

function ev(id: number, segs: Record<string, number>, pressure?: Record<string, unknown>): WireEvent {
  return {
    id,
    type: 'context_composition',
    payload: { agent: 'a', segs, ...(pressure ?? {}) },
  } as unknown as WireEvent;
}

const PRESSURE = {
  pressure_tokens: 120_000,
  window_tokens: 200_000,
  window_pct: 0.6,
  pressure_baseline: 'usage',
};

describe('ContextWindowRing', () => {
  beforeEach(() => {
    useSessionStore.setState({ events: [] });
  });
  afterEach(() => cleanup());

  it('有压力读数时渲染环与中心百分比', () => {
    useSessionStore.setState({
      events: [ev(1, { soul: 100, prompt: 500, tools: 3000 }, PRESSURE)],
    });
    const { container } = render(<ContextWindowRing />);
    const ring = container.querySelector('.context-ring');
    expect(ring).not.toBeNull();
    // 中心百分比 = window_pct（60%）——不是段位构成之和
    expect(container.querySelector('.context-ring-label')?.textContent).toBe('60');
    expect(ring?.getAttribute('aria-valuenow')).toBe('60');
  });

  it('无压力读数时不渲染（空环是噪声）', () => {
    useSessionStore.setState({ events: [ev(1, { soul: 100, prompt: 500 })] });
    const { container } = render(<ContextWindowRing />);
    expect(container.querySelector('.context-ring')).toBeNull();
  });

  it('旧事件窗无构成事件时不渲染', () => {
    useSessionStore.setState({
      events: [{ id: 2, type: 'text', payload: {} } as unknown as WireEvent],
    });
    const { container } = render(<ContextWindowRing />);
    expect(container.querySelector('.context-ring')).toBeNull();
  });

  it('占比超 100% 时百分比夹到 100（不显示 128%）', () => {
    useSessionStore.setState({
      events: [ev(1, { tools: 100 }, { ...PRESSURE, window_pct: 1.28 })],
    });
    const { container } = render(<ContextWindowRing />);
    expect(container.querySelector('.context-ring-label')?.textContent).toBe('100');
  });
});
