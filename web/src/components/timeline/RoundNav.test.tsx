// 轮次导航（批次628）：>1 轮才显形；下拉项=第 N 轮 + 摘要 + 时间，点击回传事件锚点。
// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { RoundNav } from './RoundNav';

const rounds = [
  { evId: 11, text: '第一轮：磁盘告警', at: '2026-11-20T10:00:00+08:00' },
  { evId: 12, text: '第二轮：内存趋势', at: '2026-11-20T10:05:00+08:00' },
  { evId: 13, text: '第三轮：处置优先级', at: '2026-11-20T10:10:00+08:00' },
];

describe('RoundNav 轮次导航（批次628）', () => {
  afterEach(() => cleanup());

  it('单轮不显形（无导航需求）', () => {
    render(<AntApp><RoundNav rounds={rounds.slice(0, 1)} onJump={() => undefined} /></AntApp>);
    expect(screen.queryByLabelText('轮次导航')).toBeNull();
  });

  it('多轮：按钮显示当前轮，点开可选历史轮并回传锚点', async () => {
    const onJump = vi.fn();
    render(<AntApp><RoundNav rounds={rounds} onJump={onJump} /></AntApp>);
    const btn = screen.getByLabelText('轮次导航');
    expect(btn.textContent).toContain('第 3 轮');
    fireEvent.click(btn);
    const first = await screen.findByText('第 1 轮');
    fireEvent.click(first);
    expect(onJump).toHaveBeenCalledWith(11);
  });
});