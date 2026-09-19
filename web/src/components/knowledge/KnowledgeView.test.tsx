// KnowledgeView 组件测试（jsdom）：mock API 层，验证元信息展示/检索命中列表/未启用降级。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor, fireEvent } from '@testing-library/react';
import { KnowledgeView } from './KnowledgeView';
import { searchKnowledge, type KnowledgeSearchView } from '../../api/knowledge';

beforeAll(() => {
  // antd 响应式栅格在 jsdom 无 matchMedia（同 OverviewView.test 约定）
  window.matchMedia = ((q: string) => ({
    matches: false, media: q, onchange: null,
    addListener: () => {}, removeListener: () => {},
    addEventListener: () => {}, removeEventListener: () => {},
    dispatchEvent: () => false,
  })) as unknown as typeof window.matchMedia;
});

vi.mock('../../api/knowledge', () => ({
  searchKnowledge: vi.fn(async (): Promise<KnowledgeSearchView> => ({
    enabled: true,
    total_docs: 12,
    hits: [],
  })),
}));

import { searchKnowledge as sk } from '../../api/knowledge';
const mocked = vi.mocked(sk);

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

describe('KnowledgeView', () => {
  it('首屏拉元信息并展示文档计数', async () => {
    render(<KnowledgeView />);
    await waitFor(() => expect(screen.getByText(/本地知识库 12 篇/)).toBeTruthy());
    expect(searchKnowledge).toHaveBeenCalledWith('');
  });

  it('检索命中渲染 doc/snippet/score', async () => {
    // 按参数分流：首屏 effect 消费 ''（元信息），检索词命中走 fixture——
    // mockResolvedValueOnce 会被首屏调用吃掉（实弹教训）。
    mocked.mockImplementation(async (q: string) =>
      q === ''
        ? { enabled: true, total_docs: 12, hits: [] }
        : { enabled: true, total_docs: 12, hits: [{ doc: 'cases/0919.md', snippet: 'OOM 处理经验：先看 dmesg', score: 0.87 }] },
    );
    render(<KnowledgeView />);
    const input = await screen.findByPlaceholderText(/检索运维知识/);
    fireEvent.change(input, { target: { value: 'OOM' } });
    fireEvent.keyDown(input, { key: 'Enter', code: 'Enter' });
    await waitFor(() => expect(screen.getByText('cases/0919.md')).toBeTruthy());
    expect(screen.getByText(/OOM 处理经验/)).toBeTruthy();
    expect(screen.getByText('0.870')).toBeTruthy();
  });

  it('未启用降级说明', async () => {
    mocked.mockResolvedValue({ enabled: false, total_docs: 0, hits: [] });
    render(<KnowledgeView />);
    await waitFor(() => expect(screen.getByText('知识库未启用')).toBeTruthy());
  });
});
