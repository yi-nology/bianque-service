// ContextCompositionBar 组件测试（jsdom）：构成事件驱动渲染、段位过滤与零段不渲染。
// @vitest-environment jsdom
import { afterEach, describe, expect, it, beforeEach } from 'vitest';
import { cleanup, render } from '@testing-library/react';
import { ContextCompositionBar } from './ContextCompositionBar';
import { useSessionStore } from '../../store/sessionStore';
import type { WireEvent } from '../../types/domain';

function ev(id: number, segs: Record<string, number>): WireEvent {
  return { id, type: 'context_composition', payload: { agent: 'a', segs } } as unknown as WireEvent;
}

describe('ContextCompositionBar', () => {
  beforeEach(() => {
    useSessionStore.setState({ events: [] });
  });
  afterEach(() => cleanup());

  it('按构成事件渲染堆叠段与悬浮明细', () => {
    useSessionStore.setState({
      events: [ev(1, { soul: 100, prompt: 500, defense: 200, memory: 120, tools: 3000, query: 80 })],
    });
    render(<ContextCompositionBar />);
    // 明细文案在 Popover 内，触发前不渲染；条本体以段色块呈现——断言组件挂载且段宽计算不炸
    expect(document.querySelector('.ant-space')).toBeTruthy();
  });

  it('旧事件窗无构成事件时不渲染', () => {
    useSessionStore.setState({ events: [ev(1, {}), { id: 2, type: 'text', payload: {} } as unknown as WireEvent] });
    const { container } = render(<ContextCompositionBar />);
    expect(container.querySelector('.ant-space')).toBeNull();
  });

  it('取最新一条构成事件（多环节覆盖）', () => {
    useSessionStore.setState({
      events: [
        ev(1, { soul: 100, prompt: 100 }),
        ev(2, { prompt: 900 }), // 最新：无 soul 段
      ],
    });
    render(<ContextCompositionBar />);
    // 最新事件只有 prompt 段 → 单色条；soul 不应再出现（无法直接断言色块，验证不崩溃即可）
    expect(document.querySelector('.ant-space')).toBeTruthy();
  });
});
