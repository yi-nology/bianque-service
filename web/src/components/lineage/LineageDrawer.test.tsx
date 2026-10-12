// LineageDrawer 组件测试（jsdom，批次三百二十三）：mock lineage API 层——
// 开抽屉即拉焦点子图 / 深度切换重查 / 点节点清单换焦点（refetch 新焦点+历史回退）/
// 错误态显形与重试。SVG 图是装饰面，断言走节点清单按钮路（无障碍等价面同源）。
// 查询坑钉档：节点名同时出现在 SVG <text> 与清单 Button——文本断言必须走
// role=button（清单唯一）；antd 双汉字按钮自动插空格（「重试」→「重 试」），
// 名称匹配一律 \s* 正则。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import type { LineageView } from '../../types/api';

const getLineage = vi.fn();
vi.mock('../../api/lineage', () => ({
  getLineage: (...args: unknown[]) => getLineage(...args),
}));

import { LineageDrawer } from './LineageDrawer';

beforeAll(() => {
  window.matchMedia = ((q: string) => ({
    matches: false, media: q, onchange: null,
    addListener: () => {}, removeListener: () => {},
    addEventListener: () => {}, removeEventListener: () => {},
    dispatchEvent: () => false,
  })) as unknown as typeof window.matchMedia;
});

afterEach(() => {
  cleanup();
  getLineage.mockReset();
});

const n = (kind: string, name: string) => ({ kind, name });

const view: LineageView = {
  focus: n('expert', 'specialists/io-analysis'),
  nodes: [n('expert', 'specialists/io-analysis'), n('skill', 'log-analysis'), n('server', 'sysprobe')],
  edges: [
    { from: n('expert', 'specialists/io-analysis'), to: n('skill', 'log-analysis'), relation: 'skill' },
    { from: n('expert', 'specialists/io-analysis'), to: n('server', 'sysprobe'), relation: 'grants' },
  ],
};

const skillView: LineageView = {
  focus: n('skill', 'log-analysis'),
  nodes: [n('skill', 'log-analysis'), n('expert', 'specialists/io-analysis')],
  edges: [{ from: n('skill', 'log-analysis'), to: n('expert', 'specialists/io-analysis'), relation: 'skill' }],
};

describe('LineageDrawer', () => {
  it('打开即按入口焦点拉取（depth 缺省 1），节点清单显形', async () => {
    getLineage.mockResolvedValue(view);
    render(<LineageDrawer focus="specialists/io-analysis" onClose={() => {}} />);
    await waitFor(() => expect(getLineage).toHaveBeenCalledWith('specialists/io-analysis', 1));
    // 清单按钮面（role 唯一，不与 SVG <text> 撞）
    expect(await screen.findByRole('button', { name: 'log-analysis' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'sysprobe' })).toBeTruthy();
    // 分组头显形（专家/技能/MCP 计数）
    expect(screen.getByText('技能（1）')).toBeTruthy();
  });

  it('深度切到 2 跳 → 以同焦点重查', async () => {
    getLineage.mockResolvedValue(view);
    render(<LineageDrawer focus="specialists/io-analysis" onClose={() => {}} />);
    await waitFor(() => expect(getLineage).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByText('2 跳'));
    await waitFor(() => expect(getLineage).toHaveBeenCalledWith('specialists/io-analysis', 2));
  });

  it('点节点清单换焦点重查，回退栈恢复旧焦点', async () => {
    getLineage.mockResolvedValue(view);
    render(<LineageDrawer focus="specialists/io-analysis" onClose={() => {}} />);
    await waitFor(() => expect(getLineage).toHaveBeenCalledTimes(1));

    getLineage.mockResolvedValue(skillView);
    fireEvent.click(screen.getByRole('button', { name: 'log-analysis' }));
    await waitFor(() => expect(getLineage).toHaveBeenCalledWith('log-analysis', 1));

    // 回退：恢复入口焦点并重查
    getLineage.mockResolvedValue(view);
    fireEvent.click(screen.getByRole('button', { name: /回\s*退/ }));
    await waitFor(() => expect(getLineage).toHaveBeenCalledTimes(3));
    expect(getLineage).toHaveBeenLastCalledWith('specialists/io-analysis', 1);
  });

  it('错误态：Alert 显形 + 重试按钮再拉', async () => {
    getLineage.mockRejectedValue(new Error('未知血缘焦点: nope'));
    render(<LineageDrawer focus="nope" onClose={() => {}} />);
    expect(await screen.findByText('未知血缘焦点: nope')).toBeTruthy();
    getLineage.mockResolvedValue(view);
    fireEvent.click(screen.getByRole('button', { name: /重\s*试/ }));
    await waitFor(() => expect(getLineage).toHaveBeenCalledTimes(2));
  });

  it('关闭态（focus=null）不拉取', () => {
    render(<LineageDrawer focus={null} onClose={() => {}} />);
    expect(getLineage).not.toHaveBeenCalled();
  });
});
