// 时间线加载骨架与断连提示（批次623）：首屏事件回填/重连空窗不再是一片纯白。
// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { StaleNote, TimelineSkeleton, LiveActivity } from './statusIndicators';
import { useSessionStore } from '../../store/sessionStore';

describe('时间线加载态（批次623）', () => {
  afterEach(() => cleanup());

  it('骨架：role=status + 可读标签（不是空白）', () => {
    render(<TimelineSkeleton />);
    const el = screen.getByRole('status', { name: '正在同步会话历史' });
    expect(el).toBeTruthy();
    expect(el.className).toContain('chat-timeline-skeleton');
  });

  it('断连提示：文案 + 点击触发重连', () => {
    const onReconnect = vi.fn();
    render(<AntApp><StaleNote onReconnect={onReconnect} /></AntApp>);
    expect(screen.getByText(/内容可能不是最新/)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '重新连接' }));
    expect(onReconnect).toHaveBeenCalledTimes(1);
  });
});

// 底部状态唯一出口（本次）：此前 GeneratingSlot 与 LiveOutputStream 各播一条状态，
// 同一会话同屏出现「正在诊断」与「正在输出」；空白分片还会建出「有头无身」的空壳卡。
describe('LiveActivity 单一状态出口（本次）', () => {
  const deltaKey = (kind: string, step: number, it: number) => `${kind}:${step}:${it}`;

  beforeEach(() => {
    useSessionStore.setState({
      selectedId: 's1',
      session: { session_id: 's1', status: 'running' } as never,
      events: [],
      deltas: {},
      steps: [],
    });
  });
  afterEach(() => cleanup());

  it('无流式内容：只播活动条「正在诊断」，计时走人读格式（不是裸秒数）', () => {
    const { container } = render(<LiveActivity since={Date.now() - 164_000} showPanel />);
    expect(container.querySelector('[data-testid="chat-activity"]')?.textContent).toContain('正在诊断');
    expect(container.querySelector('[data-testid="live-output"]')).toBeNull();
    // 164s → 2m44s（回归钉子：裸 `164s` 曾在这里）
    expect(container.textContent).toMatch(/2m4[0-9]s/);
    expect(container.textContent).not.toContain('164s');
  });

  it('有正文流：流式卡接替，同屏不再出现「正在诊断」（双写已消除）', () => {
    useSessionStore.setState({ deltas: { [deltaKey('text', 7, 1)]: { text: '正在写结论', lastSeq: 1, agent: 'a' } } });
    const { container } = render(<LiveActivity since={Date.now()} showPanel />);
    expect(container.querySelector('[data-testid="live-output"]')?.textContent).toContain('正在输出');
    expect(container.textContent).not.toContain('正在诊断');
    expect(container.querySelector('[data-testid="chat-activity"]')).toBeNull();
  });

  it('树形视图（showPanel=false）：只播相位词，不在底部重复建卡', () => {
    useSessionStore.setState({ deltas: { [deltaKey('text', 7, 1)]: { text: 'x', lastSeq: 1, agent: 'a' } } });
    const { container } = render(<LiveActivity since={Date.now()} showPanel={false} />);
    expect(container.querySelector('[data-testid="live-output"]')).toBeNull();
    expect(container.querySelector('[data-testid="chat-activity"]')?.textContent).toContain('正在输出');
  });

  it('流式卡计时按「这一路输出」起算，不重复顶栏的会话总耗时', () => {
    useSessionStore.setState({ deltas: { [deltaKey('text', 7, 1)]: { text: 'x', lastSeq: 1, agent: 'a' } } });
    const { container } = render(<LiveActivity since={Date.now() - 164_000} showPanel />);
    const card = container.querySelector('[data-testid="live-output"]');
    expect(card?.textContent).toMatch(/<1s/);
    expect(container.textContent).not.toMatch(/2m4[0-9]s/);
  });

  it('纯空白分片：不建「有头无身」的空壳卡，回落活动条', () => {
    useSessionStore.setState({ deltas: { [deltaKey('text', 7, 1)]: { text: ' \n\t ', lastSeq: 1, agent: 'a' } } });
    const { container } = render(<LiveActivity since={Date.now()} showPanel />);
    expect(container.querySelector('[data-testid="live-output"]')).toBeNull();
    expect(container.querySelector('[data-testid="chat-activity"]')?.textContent).toContain('正在诊断');
  });

  it('非运行态：活动面整体不渲染', () => {
    useSessionStore.setState({ session: { session_id: 's1', status: 'succeeded' } as never });
    const { container } = render(<LiveActivity since={Date.now()} showPanel />);
    expect(container.textContent).toBe('');
  });
});