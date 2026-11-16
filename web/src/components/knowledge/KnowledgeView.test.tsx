// KnowledgeView 组件测试（jsdom）：mock API 层，验证状态显形面（后端形态/语料构成）/
// 召回测试命中（heading 出处/topK）/未启用降级/文档管理表（来源徽标+admin 写面）。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor, fireEvent } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { KnowledgeView } from './KnowledgeView';
import {
  getKnowledgeDoc,
  getKnowledgeStatus,
  listKnowledgeDocs,
  promoteKnowledgeDoc,
  searchKnowledge,
  type KnowledgeSearchView,
  type KnowledgeStatusView,
} from '../../api/knowledge';
import { useAuthStore } from '../../store/authStore';
import { usePageHeaderStore } from '../../store/pageHeaderStore';

// Tab 切换器上移到页面标题行后，视图自身不再渲染它——测试要把发布出来的那份挂出来再点。
function mountHeaderActions() {
  const actions = usePageHeaderStore.getState().actions;
  if (!actions) throw new Error('视图未向标题行发布 Tab 切换器');
  render(<>{actions}</>);
}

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
    enabled: true, total_docs: 12, hits: [],
  })),
  getKnowledgeStatus: vi.fn(async (): Promise<KnowledgeStatusView> => ({
    enabled: true, backend: 'hybrid', embedding_model: 'bge-small-zh', embedding_dim: 512,
    total_docs: 136, cases_docs: 132, manual_docs: 4, group_count: 107, flywheel_cap: 5, dir: 'knowledge',
    pack_docs: 0,
  })),
  listKnowledgeDocs: vi.fn(async () => ({
    total: 2,
    docs: [
      { name: '0908-a.md', path: 'cases/0908-a.md', source: 'cases', title: '案例 0908-a：检查本机内存', group: '检查本机内存', size_bytes: 1200, updated_at: 1760000000 },
      { name: 'oom-triage.md', path: 'oom-triage.md', source: 'manual', title: 'OOM 排查手册', group: 'oom 排查手册', size_bytes: 300, updated_at: 1750000000 },
    ],
  })),
  getKnowledgeDoc: vi.fn(async (path: string) => ({
    name: path, path, content: '# 手册\n\n内容', chunk_count: 2, chunks: ['【手册】内容', '【附录】更多'],
  })),
  createKnowledgeDoc: vi.fn(),
  deleteKnowledgeDoc: vi.fn(),
  promoteKnowledgeDoc: vi.fn(async () => ({
    path: 'oom-manual.md', source: 'cases/0908-a.md', bytes: 120, source_deleted: false,
  })),
  getKnowledgeInsights: vi.fn(async () => ({
    total_calls: 0, zero_hit_calls: 0, unpaired: 0, window_days: 7,
    doc_heat: [], zero_hit_queries: [], trend: [],
  })),
  listKnowledgeGroups: vi.fn(async () => ({ groups: [], total_groups: 0, total_cases: 0, cap: 5 })),
  collapseKnowledgeGroup: vi.fn(),
}));

import { searchKnowledge as sk } from '../../api/knowledge';
const mockedSearch = vi.mocked(searchKnowledge);

// 状态 fixture（clearAllMocks 不还原 mockResolvedValue——前一例的 disabled 覆写会渗漏，
// 文档管理用例各自显式重设）
const hybridStatus: KnowledgeStatusView = {
  enabled: true, backend: 'hybrid', embedding_model: 'bge-small-zh', embedding_dim: 512,
  total_docs: 136, cases_docs: 132, manual_docs: 4, group_count: 107, flywheel_cap: 5, dir: 'knowledge',
  pack_docs: 0,
};

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
  useAuthStore.setState({ role: 'anonymous' });
});

describe('KnowledgeView', () => {
  it('状态显形面：hybrid 形态徽标+语料构成+飞轮治理（替代硬编码 TF-IDF 文案）', async () => {
    render(<AntApp><KnowledgeView /></AntApp>);
    await waitFor(() => expect(screen.getByText(/hybrid 检索/)).toBeTruthy());
    await waitFor(() => expect(screen.getByText(/文档 136 篇（案例 132 · 手册 4）/)).toBeTruthy());
    await waitFor(() => expect(screen.getByText(/知识组 107/)).toBeTruthy());
    expect(getKnowledgeStatus).toHaveBeenCalled();
    expect(listKnowledgeDocs).toHaveBeenCalled();
  });

  it('召回测试：命中渲染 doc/heading 出处/snippet/score', async () => {
    // 按参数分流：首屏 effect 消费 ''（元信息），检索词命中走 fixture——
    // mockResolvedValueOnce 会被首屏调用吃掉（实弹教训）。
    mockedSearch.mockImplementation(async (q: string) =>
      q === ''
        ? { enabled: true, total_docs: 12, hits: [] }
        : {
            enabled: true, total_docs: 12,
            hits: [{ doc: 'cases/0919.md', snippet: 'OOM 处理经验：先看 dmesg', score: 0.87, heading: '内存排查', pack: '' }],
          },
    );
    render(<AntApp><KnowledgeView /></AntApp>);
    const input = await screen.findByPlaceholderText(/检索运维知识/);
    fireEvent.change(input, { target: { value: 'OOM' } });
    fireEvent.keyDown(input, { key: 'Enter', code: 'Enter' });
    await waitFor(() => expect(screen.getByText('cases/0919.md')).toBeTruthy());
    expect(screen.getByText(/OOM 处理经验/)).toBeTruthy();
    expect(screen.getByText('0.8700')).toBeTruthy(); // 4 位小数（RRF/TF-IDF 小数量级，3 位截 0.000）
    expect(screen.getByText('内存排查')).toBeTruthy(); // heading 出处徽标
    expect(sk).toHaveBeenCalledWith('OOM', 8, 'hybrid'); // topK 缺省 8+路缺省 hybrid 透传（批三百一十五）
  });

  it('未启用降级说明', async () => {
    vi.mocked(getKnowledgeStatus).mockResolvedValue({
      enabled: false, backend: 'disabled', embedding_model: '', embedding_dim: 0,
      total_docs: 0, cases_docs: 0, manual_docs: 0, group_count: 0, flywheel_cap: 0, dir: '',
      pack_docs: 0,
    });
    render(<AntApp><KnowledgeView /></AntApp>);
    await waitFor(() => expect(screen.getByText('知识库未启用')).toBeTruthy());
  });

  it('文档管理表：来源徽标+匿名无写面', async () => {
    vi.mocked(getKnowledgeStatus).mockResolvedValue(hybridStatus);
    render(<AntApp><KnowledgeView /></AntApp>);
    // Tab 切换器已上移到**页面标题行**（octop PageShell 的 pathTabs 槽）⇒ 视图自身
    // 不再渲染它，改为发布到标题行槽；测试要把发布出来的那份挂出来再点。
    mountHeaderActions();
    fireEvent.click(await screen.findByRole('radio', { name: /文档管理/ }));
    await waitFor(() => expect(screen.getByText('OOM 排查手册')).toBeTruthy());
    expect(screen.getByText('飞轮案例')).toBeTruthy();
    expect(screen.queryByText('新建')).toBeNull(); // 匿名不显写面（后端 requireAdmin 同源）
  });

  it('文档管理表：admin 显新建写面+详情抽屉拉切块预览', async () => {
    vi.mocked(getKnowledgeStatus).mockResolvedValue(hybridStatus);
    useAuthStore.setState({ role: 'admin' });
    render(<AntApp><KnowledgeView /></AntApp>);
    mountHeaderActions();
    fireEvent.click(await screen.findByRole('radio', { name: /文档管理/ }));
    await waitFor(() => expect(screen.getByText('新建')).toBeTruthy());
    fireEvent.click(await screen.findByText('OOM 排查手册'));
    await waitFor(() => expect(getKnowledgeDoc).toHaveBeenCalledWith('oom-triage.md'));
    await waitFor(() => expect(screen.getByText(/切块预览（2 块）/)).toBeTruthy());
    expect(screen.getByText(/【手册】内容/)).toBeTruthy();
  });

  it('案例行显「提升」入口（手册行不显——手册提升手册无意义）', async () => {
    vi.mocked(getKnowledgeStatus).mockResolvedValue(hybridStatus);
    useAuthStore.setState({ role: 'admin' });
    render(<AntApp><KnowledgeView /></AntApp>);
    mountHeaderActions();
    fireEvent.click(await screen.findByRole('radio', { name: /文档管理/ }));
    await waitFor(() => expect(screen.getByText('新建')).toBeTruthy());
    // 飞轮案例行有提升入口；手册行没有（一个「提升」按钮）。
    const promoteBtns = await screen.findAllByText('提升');
    expect(promoteBtns.length).toBe(1);
  });

  it('提升为手册：填名后调提升端点（源案例路径透传）', async () => {
    vi.mocked(getKnowledgeStatus).mockResolvedValue(hybridStatus);
    useAuthStore.setState({ role: 'admin' });
    render(<AntApp><KnowledgeView /></AntApp>);
    mountHeaderActions();
    fireEvent.click(await screen.findByRole('radio', { name: /文档管理/ }));
    await waitFor(() => expect(screen.getByText('新建')).toBeTruthy());
    fireEvent.click((await screen.findAllByText('提升'))[0]);
    await waitFor(() => expect(screen.getByPlaceholderText(/手册名/)).toBeTruthy());
    fireEvent.change(screen.getByPlaceholderText(/手册名/), { target: { value: 'oom-manual' } });
    // 弹窗主按钮带图标，按 class 定位（可访问名受 icon 影响，role+name 查询不稳）。
    await waitFor(() => expect(document.querySelectorAll('.ant-modal .ant-btn-primary').length).toBeGreaterThan(0));
    fireEvent.click(document.querySelector('.ant-modal .ant-btn-primary') as HTMLElement);
    await waitFor(() =>
      expect(promoteKnowledgeDoc).toHaveBeenCalledWith('cases/0908-a.md', 'oom-manual', expect.any(String), false),
    );
  });
});
