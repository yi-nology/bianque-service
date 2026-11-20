// 时间线加载骨架与断连提示（批次623）：首屏事件回填/重连空窗不再是一片纯白。
// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { StaleNote, TimelineSkeleton } from './statusIndicators';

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