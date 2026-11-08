// 断连胶囊（批三百，重连状态透出）：重试计数显形+「立即重连」触发 bumpReconnect；
// 文案纠错面（无「轮询补齐」不实表述）顺手钉住。
// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { ConnectionChip, UnknownEventsChip } from './ConnectionChip';
import { useSessionStore } from '../../store/sessionStore';

afterEach(() => {
  cleanup();
  useSessionStore.setState({ reconnectCount: 0, reconnectTick: 0, unknownKinds: {} });
});

describe('ConnectionChip', () => {
  it('零计数不带括注；计数显形「已重试 N 次」；点击立即重连推进 tick', () => {
    render(<ConnectionChip />);
    expect(screen.getByRole('status').textContent).toContain('连接断开');
    expect(screen.getByRole('status').textContent).not.toContain('已重试');

    act(() => useSessionStore.setState({ reconnectCount: 3 }));
    expect(screen.getByRole('status').textContent).toContain('已重试 3 次');

    fireEvent.click(screen.getByText('立即重连'));
    expect(useSessionStore.getState().reconnectTick).toBe(1);
  });
});

// 未知事件胶囊（P2 可观测）：未知帧必须**可见**，否则又回到静默黑洞。
// 按 kind 聚合（2 类 / 3 条），不是逐条列原文。
describe('UnknownEventsChip', () => {
  it('无未知类型不渲染（不占位）', () => {
    const { container } = render(<UnknownEventsChip />);
    expect(container.querySelector('[role="status"]')).toBeNull();
  });

  it('有未知类型：按 kind 聚合显形（2 类 / 3 条）', () => {
    act(() => useSessionStore.setState({ unknownKinds: { brand_new: 2, another: 1 } }));
    render(<UnknownEventsChip />);
    expect(screen.getByRole('status').textContent).toContain('未知事件 2 类 · 3 条');
  });
});
