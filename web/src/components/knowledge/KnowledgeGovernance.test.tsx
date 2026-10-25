// 检索观测 + 知识组治理台组件测试（jsdom，批次四百四十九 A1/A2）。
//
// 钉的是**口径在 UI 上不被说错**——观测面最危险的失效不是算错，而是把话说反：
//  - 零命中与「未配对」必须分开显示（工具故障 ≠ 语料缺口）；
//  - 零命中率按 total_calls 算（分母是调用数，不是命中数）；
//  - 组视图的「可折叠」= 案例数 - 1（保最新一条），且饱和徽标在达上限时出现。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor, fireEvent } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { KnowledgeInsightsView } from './KnowledgeInsightsView';
import { KnowledgeGroupsView } from './KnowledgeGroupsView';
import {
  collapseKnowledgeGroup,
  getKnowledgeInsights,
  listKnowledgeGroups,
  type KnowledgeInsightsView as InsightsVM,
  type KnowledgeGroupListView,
} from '../../api/knowledge';

// antd v5 的 message/modal 走 App.useApp ⇒ 组件必须挂在 <App> 上下文里
// （否则 modal.confirm is not a function——实弹教训）。
const wrap = (ui: React.ReactElement) => render(<AntApp>{ui}</AntApp>);

beforeAll(() => {
  window.matchMedia = ((q: string) => ({
    matches: false, media: q, onchange: null,
    addListener: () => {}, removeListener: () => {},
    addEventListener: () => {}, removeEventListener: () => {},
    dispatchEvent: () => false,
  })) as unknown as typeof window.matchMedia;
});

vi.mock('../../api/knowledge', () => ({
  getKnowledgeInsights: vi.fn(),
  listKnowledgeGroups: vi.fn(),
  collapseKnowledgeGroup: vi.fn(),
}));

const insightsFixture: InsightsVM = {
  total_calls: 40,
  zero_hit_calls: 10,
  unpaired: 4,
  window_days: 7,
  doc_heat: [
    { doc: 'cases/a.md', hits: 12, last_at: '2026-10-20T09:00:00Z' },
    { doc: 'oom-manual.md', hits: 5, last_at: '2026-10-19T09:00:00Z' },
  ],
  zero_hit_queries: [{ query: '交换机配置模板', count: 3, last_at: '2026-10-20T09:00:00Z' }],
  trend: [{ week: '2026-10-19', calls: 40, zero_hits: 10 }],
};

const groupsFixture: KnowledgeGroupListView = {
  total_groups: 1,
  total_cases: 5,
  cap: 5,
  groups: [
    {
      key: 'oom排查',
      title: '案例 0908-a：OOM 排查',
      cases: 5,
      cap: 5,
      saturated: true,
      redundant: 4,
      last_at: '2026-10-20T09:00:00Z',
      docs: [
        { path: 'cases/0908-a.md', name: '0908-a.md', title: '案例 0908-a：OOM 排查', updated_at: 1760000000, team_slug: '' },
        { path: 'cases/0908-b.md', name: '0908-b.md', title: '案例 0908-b：OOM 排查', updated_at: 1750000000, team_slug: '' },
      ],
    },
  ],
};

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

describe('KnowledgeInsightsView', () => {
  it('调用数/零命中/未配对三者分列（未配对不并入零命中）', async () => {
    vi.mocked(getKnowledgeInsights).mockResolvedValue(insightsFixture);
    const { container } = wrap(<KnowledgeInsightsView onCreateDoc={() => {}} />);
    // 指标值取卡片内 strong 元素——SVG 坐标轴刻度里也有同名数字，全文匹配会撞多元素。
    await waitFor(() => expect(container.querySelectorAll('strong').length).toBeGreaterThan(0));
    const strongs = Array.from(container.querySelectorAll('strong')).map((e) => e.textContent);
    expect(strongs).toContain('40'); // 检索调用数
    expect(strongs).toContain('10'); // 零命中数
    expect(strongs).toContain('4'); // 未配对数
    // 未配对单独成项并带口径标签（工具异常 ≠ 语料缺口）。
    expect(screen.getByText(/未配对（工具异常\/超时）/)).toBeTruthy();
    // 零命中率 = 10/40 = 25%（徽标与进度条各一处，取存在即可）。
    expect(screen.getAllByText('25%').length).toBeGreaterThan(0);
  });

  it('零命中榜可一键补料（query 传给回调）', async () => {
    vi.mocked(getKnowledgeInsights).mockResolvedValue(insightsFixture);
    const onCreateDoc = vi.fn();
    wrap(<KnowledgeInsightsView onCreateDoc={onCreateDoc} />);
    const btn = await screen.findByRole('button', { name: '补料' });
    fireEvent.click(btn);
    expect(onCreateDoc).toHaveBeenCalledWith('交换机配置模板');
  });

  it('无检索调用时给出「检索面还没被用起来」的降级说明', async () => {
    vi.mocked(getKnowledgeInsights).mockResolvedValue({
      total_calls: 0, zero_hit_calls: 0, unpaired: 0, window_days: 7,
      doc_heat: [], zero_hit_queries: [], trend: [],
    });
    wrap(<KnowledgeInsightsView onCreateDoc={() => {}} />);
    await waitFor(() => expect(screen.getByText(/检索面还没被用起来/)).toBeTruthy());
  });
});

describe('KnowledgeGroupsView', () => {
  it('组视图：案例数/饱和徽标/可折叠数', async () => {
    vi.mocked(listKnowledgeGroups).mockResolvedValue(groupsFixture);
    wrap(<KnowledgeGroupsView canWrite />);
    await waitFor(() => expect(screen.getByText(/1 组 · 5 个案例/)).toBeTruthy());
    expect(screen.getByText('饱和')).toBeTruthy();
    // 可折叠 = 案例数 - 1（保最新一条）。
    await waitFor(() => expect(screen.getByText('4')).toBeTruthy());
    expect(screen.getByText('可折叠')).toBeTruthy();
  });

  it('折叠：确认后按「保最新 N 个」调用折叠端点（保留条数可配）', async () => {
    vi.mocked(listKnowledgeGroups).mockResolvedValue(groupsFixture);
    vi.mocked(collapseKnowledgeGroup).mockResolvedValue({
      group_key: 'oom排查', kept: 3, removed: 2, removed_paths: [], vector_removed: true,
    });
    const { container } = wrap(<KnowledgeGroupsView canWrite />);
    // 按 class 找行内「折叠」按钮（文本查询会撞上表头「可折叠」列名；antd link
    // 按钮的可访问名受 icon 影响，role+name 查询不稳）。
    await waitFor(() => expect(container.querySelectorAll('.ant-btn-link').length).toBeGreaterThan(0));
    const btn = Array.from(container.querySelectorAll('.ant-btn-link')).find((b) => b.textContent?.includes('折叠'));
    expect(btn).toBeTruthy();
    fireEvent.click(btn!);
    // 确认弹窗（antd Modal 挂到 body）：取弹窗内主按钮。
    await waitFor(() => expect(document.querySelectorAll('.ant-modal-confirm .ant-btn-primary').length).toBeGreaterThan(0));
    const ok = document.querySelector('.ant-modal-confirm .ant-btn-primary') as HTMLElement;
    fireEvent.click(ok);
    await waitFor(() => expect(collapseKnowledgeGroup).toHaveBeenCalledWith('oom排查', 1));
  });

  it('保留条数可调（超大组保留 1 条过于激进 ⇒ 治理者自己定）', async () => {
    vi.mocked(listKnowledgeGroups).mockResolvedValue(groupsFixture);
    vi.mocked(collapseKnowledgeGroup).mockResolvedValue({
      group_key: 'oom排查', kept: 3, removed: 2, removed_paths: [], vector_removed: true,
    });
    const { container } = wrap(<KnowledgeGroupsView canWrite />);
    await waitFor(() => expect(container.querySelectorAll('.ant-btn-link').length).toBeGreaterThan(0));
    // 保留条数输入框（默认 1）。
    const input = container.querySelector('.ant-input-number-input') as HTMLInputElement;
    expect(input).toBeTruthy();
    fireEvent.change(input, { target: { value: '3' } });
    const btn = Array.from(container.querySelectorAll('.ant-btn-link')).find((b) => b.textContent?.includes('折叠'));
    fireEvent.click(btn!);
    await waitFor(() => expect(document.querySelectorAll('.ant-modal-confirm .ant-btn-primary').length).toBeGreaterThan(0));
    fireEvent.click(document.querySelector('.ant-modal-confirm .ant-btn-primary') as HTMLElement);
    await waitFor(() => expect(collapseKnowledgeGroup).toHaveBeenCalledWith('oom排查', 3));
  });

  it('无写面时不显折叠入口', async () => {
    vi.mocked(listKnowledgeGroups).mockResolvedValue(groupsFixture);
    wrap(<KnowledgeGroupsView canWrite={false} />);
    await waitFor(() => expect(screen.getByText(/1 组 · 5 个案例/)).toBeTruthy());
    expect(document.querySelectorAll('.ant-btn-link').length).toBe(0);
  });
});
