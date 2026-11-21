// SessionHistory 组件测试（jsdom）：时间分组折叠/持久化/过滤强制展开/选中跟随滚动/
// 折叠组选中提示点/键盘选中/深链数据后到补滚。
// store 用真实 zustand（setState 注入夹具），仅 api 层 mock（键盘选中会触发详情拉取）。
// @vitest-environment jsdom
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { App as AntApp } from 'antd';
import { cleanup, fireEvent, render, screen, act } from '@testing-library/react';
import { SessionHistory } from './SessionList';
import { useSessionStore } from '../../store/sessionStore';
import type { SessionSummaryView } from '../../types/api';

vi.mock('../../api/sessions', () => ({
  deleteSession: vi.fn(async () => ({})),
  renameSession: vi.fn(async () => ({})),
  // 详情拉取永不落定：键盘选中用例只关心 selectedId 落store，不关心后续链路
  getSession: vi.fn(() => new Promise(() => {})),
  listSessions: vi.fn(async () => ({ sessions: [] })),
}));

const COLLAPSED_KEY = 'bq.console.historyGroupsCollapsed';

function fixture(over: Partial<SessionSummaryView>): SessionSummaryView {
  return {
    session_id: 's-x',
    case_id: 'case-x',
    status: 'succeeded',
    title: '会话',
    host: 'host-1',
    prompt_tokens: 0,
    completion_tokens: 0,
    llm_calls: 0,
    cost_usd: 0,
    updated_at: '',
    cluster: '',
    target_pending: false,
    ...over,
  };
}

const todayRow = fixture({ session_id: 's-today', case_id: 'c-today', title: '今晚会话', updated_at: new Date().toISOString() });
const yesterdayRow = fixture({
  session_id: 's-yesterday',
  case_id: 'c-yesterday',
  title: '昨天会话',
  updated_at: new Date(Date.now() - 24 * 3600_000).toISOString(),
});
const oldRow = fixture({ session_id: 's-old', case_id: 'c-old', title: '陈年会话', updated_at: new Date(Date.now() - 30 * 24 * 3600_000).toISOString() });
const waitingRow = fixture({ session_id: 's-wait', case_id: 'c-wait', title: '待审批会话', status: 'waiting_approval', updated_at: new Date().toISOString() });

function seedStore(sessions: SessionSummaryView[], selectedId: string | null = null) {
  useSessionStore.setState({ sessions, selectedId, listFailCount: 0 });
}

describe('SessionHistory 侧栏会话历史', () => {
  beforeAll(() => {
    window.matchMedia = ((q: string) => ({
      matches: false, media: q, onchange: null,
      addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
      dispatchEvent() { return false; },
    })) as unknown as typeof window.matchMedia;
    Element.prototype.scrollIntoView = vi.fn();
  });

  beforeEach(() => {
    localStorage.clear();
    seedStore([]);
  });

  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it('时间分组渲染：待审批置顶 + 组内计数 + 选中行标记', () => {
    seedStore([oldRow, todayRow, waitingRow, yesterdayRow], 's-today');
    render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    // 「待审批」组头与行内状态 Tag 同文案，用 role 精确锚定组头
    expect(screen.getByRole('button', { name: /待审批分组/ })).toBeTruthy();
    expect(screen.getByRole('button', { name: /今天分组/ })).toBeTruthy();
    expect(screen.getByRole('button', { name: /昨天分组/ })).toBeTruthy();
    expect(screen.getByRole('button', { name: /更早分组/ })).toBeTruthy();
    expect(screen.getByText('今晚会话')).toBeTruthy();
    // 选中行 data-selected 落标（scrollIntoView 跟随的查询锚点）
    expect(document.querySelector('[data-selected="true"]')?.textContent).toContain('今晚会话');
  });

  it('行前置状态槽：running 行挂脉冲点，终态行不挂', () => {
    const runningRow = fixture({ session_id: 's-run', case_id: 'c-run', title: '运行会话', status: 'running', updated_at: new Date().toISOString() });
    seedStore([runningRow, todayRow]);
    render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    expect(document.querySelector('.history-run-dot')).not.toBeNull();
    expect(screen.getByText('运行会话')).toBeTruthy();
    // 终态行无脉冲点（整表仅 running 行一颗）
    expect(document.querySelectorAll('.history-run-dot').length).toBe(1);
  });

  it('分组可折叠：点组头收起本组行，计数保留在 aria 标签', () => {
    seedStore([todayRow, yesterdayRow]);
    render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    fireEvent.click(screen.getByRole('button', { name: /折叠今天分组/ }));
    expect(screen.queryByText('今晚会话')).toBeNull();
    expect(screen.getByText('昨天会话')).toBeTruthy();
    // 展开态 aria 翻转
    expect(screen.getByRole('button', { name: /展开今天分组/ })).toBeTruthy();
  });

  it('折叠持久化：写入 localStorage，重挂载保持折叠', () => {
    seedStore([todayRow, yesterdayRow]);
    const { unmount } = render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    fireEvent.click(screen.getByRole('button', { name: /折叠今天分组/ }));
    expect(JSON.parse(localStorage.getItem(COLLAPSED_KEY)!)).toContain('今天');
    unmount();

    // 重挂载后今天组（含新会话）仍折叠，其余组正常渲染
    const newToday = fixture({ session_id: 's-t2', case_id: 'c-t2', title: '新会话', updated_at: new Date().toISOString() });
    seedStore([todayRow, newToday, yesterdayRow]);
    render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    expect(screen.queryByText('今晚会话')).toBeNull();
    expect(screen.queryByText('新会话')).toBeNull();
    expect(screen.getByRole('button', { name: /展开今天分组（2 个会话）/ })).toBeTruthy();
    expect(screen.getByText('昨天会话')).toBeTruthy();
  });

  it('过滤中强制展开：折叠组里的匹配项不被折叠吞掉', () => {
    seedStore([todayRow, yesterdayRow]);
    render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    fireEvent.click(screen.getByRole('button', { name: /折叠今天分组/ }));
    expect(screen.queryByText('今晚会话')).toBeNull();

    fireEvent.change(screen.getByPlaceholderText(/过滤当前列表/), { target: { value: '今晚' } });
    expect(screen.getByText('今晚会话')).toBeTruthy();
    // 不匹配的行仍被过滤掉
    expect(screen.queryByText('昨天会话')).toBeNull();
  });

  it('选中会话变化时 scrollIntoView 跟随（⌘K/深链打开场景）', () => {
    seedStore([todayRow, oldRow]);
    render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    const calls = (Element.prototype.scrollIntoView as ReturnType<typeof vi.fn>).mock.calls.length;
    act(() => {
      seedStore([todayRow, oldRow], 's-old');
    });
    expect((Element.prototype.scrollIntoView as ReturnType<typeof vi.fn>).mock.calls.length).toBeGreaterThan(calls);
  });

  it('空态与无匹配空态', () => {
    seedStore([]);
    render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    expect(screen.getByText(/暂无会话/)).toBeTruthy();
  });

  // 批次三百二十六：空态不得掩盖加载失败（生产 swap 颠簸实弹——轮询超时被静默吞，
  // 用户只见「暂无会话」误判平台无数据）。连续失败>0 时出降级警示+立即重试。
  it('加载失败降级态：警示+重试钮，且不显「暂无会话」', () => {
    seedStore([]);
    useSessionStore.setState({ listFailCount: 3 });
    const refresh = vi.fn();
    render(<AntApp><SessionHistory refresh={refresh} /></AntApp>);
    expect(screen.getByText(/会话列表加载失败（连续 3 次）/)).toBeTruthy();
    expect(screen.queryByText(/暂无会话/)).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: /立即重试/ }));
    expect(refresh).toHaveBeenCalledTimes(1);
  });

  // 失败计数契约：轮询失败累加、成功清零——降级态的判据单源在 store。
  it('refreshSessions 失败计数：失败累加/成功清零', async () => {
    const { listSessions } = await import('../../api/sessions');
    (listSessions as ReturnType<typeof vi.fn>)
      .mockRejectedValueOnce(new Error('host thrash'))
      .mockRejectedValueOnce(new Error('host thrash'));
    useSessionStore.setState({ listFailCount: 0 });
    useSessionStore.getState().refreshSessions();
    await vi.waitFor(() => expect(useSessionStore.getState().listFailCount).toBe(1));
    useSessionStore.getState().refreshSessions();
    await vi.waitFor(() => expect(useSessionStore.getState().listFailCount).toBe(2));
    (listSessions as ReturnType<typeof vi.fn>).mockResolvedValueOnce({ sessions: [todayRow] });
    useSessionStore.getState().refreshSessions();
    await vi.waitFor(() => expect(useSessionStore.getState().listFailCount).toBe(0));
  });

  it('折叠组含选中会话：组头亮提示点 + aria 提示，展开后消失', () => {
    seedStore([todayRow, oldRow], 's-today');
    render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    fireEvent.click(screen.getByRole('button', { name: /折叠今天分组/ }));
    const head = screen.getByRole('button', { name: /展开今天分组（1 个会话，含选中会话）/ });
    expect(head.querySelector('.history-group-dot')).toBeTruthy();
    // 非选中所在组（保持展开态）不亮点
    expect(screen.getByRole('button', { name: /折叠更早分组/ }).querySelector('.history-group-dot')).toBeNull();
    // 展开后行可见，提示点消失
    fireEvent.click(screen.getByRole('button', { name: /展开今天分组/ }));
    expect(screen.getByText('今晚会话')).toBeTruthy();
    expect(document.querySelector('.history-group-dot')).toBeNull();
  });

  it('键盘可达：行聚焦后 Enter 选中（store selectedId 落账）', () => {
    seedStore([todayRow, oldRow]);
    render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    const row = screen.getByText('陈年会话').closest('.history-item')!;
    expect(row.getAttribute('tabindex')).toBe('0');
    fireEvent.keyDown(row, { key: 'Enter' });
    expect(useSessionStore.getState().selectedId).toBe('s-old');
    expect(row.className).toContain('active');
  });

  it('深链数据后到：sessions 到货补滚一次，轮询刷新不重滚', () => {
    seedStore([], 's-old');
    render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    const spy = Element.prototype.scrollIntoView as ReturnType<typeof vi.fn>;
    const before = spy.mock.calls.length;
    // 10s 轮询把列表送来 → 补滚
    act(() => {
      seedStore([todayRow, oldRow], 's-old');
    });
    expect(spy.mock.calls.length).toBe(before + 1);
    // 后续轮询刷新（新数组同选中）→ 不再拽回
    act(() => {
      seedStore([todayRow, oldRow], 's-old');
    });
    expect(spy.mock.calls.length).toBe(before + 1);
  });

  it('`/` 全局聚焦过滤框；Esc 有值清空、无值交焦', () => {
    seedStore([todayRow, oldRow]);
    render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    const input = screen.getByPlaceholderText(/过滤当前列表/) as HTMLInputElement;
    // `/` 在 body 上按下 → 聚焦过滤框
    fireEvent.keyDown(window, { key: '/' });
    expect(document.activeElement).toBe(input);
    // 输入框内按 `/` 不被劫持（不触发清空/焦点迁移逻辑）
    fireEvent.change(input, { target: { value: '陈年' } });
    fireEvent.keyDown(input, { key: '/' });
    expect(input.value).toBe('陈年');
    // Esc 有值 → 清空回全列表；无值 → blur
    fireEvent.keyDown(input, { key: 'Escape' });
    expect(input.value).toBe('');
    fireEvent.keyDown(input, { key: 'Escape' });
    expect(document.activeElement).not.toBe(input);
  });

  it('过滤匹配扩展 cluster 字段', () => {
    const k8sRow = fixture({ session_id: 's-k8s', case_id: 'c-k8s', title: '集群诊断', cluster: 'prod-cluster' });
    seedStore([todayRow, k8sRow]);
    render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    fireEvent.change(screen.getByPlaceholderText(/过滤当前列表/), { target: { value: 'prod-cluster' } });
    expect(screen.getByText('集群诊断')).toBeTruthy();
    expect(screen.queryByText('今晚会话')).toBeNull();
  });

  it('滚动位置保持：切页（卸载）返回（重挂载）恢复上次位置', () => {
    // 先归零模块级残留（scroll 事件不触发则不写入）
    const first = render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    act(() => {
      seedStore([todayRow, oldRow]);
    });
    const firstEl = first.container.querySelector('.side-history-list') as HTMLElement;
    firstEl.scrollTop = 0;
    firstEl.dispatchEvent(new Event('scroll'));
    first.unmount();
    // 第二次挂载：滚到 123（jsdom 赋值不派发 scroll 事件，手动触发模拟真实滚动）
    const second = render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    act(() => {
      seedStore([todayRow, oldRow]);
    });
    const el = second.container.querySelector('.side-history-list') as HTMLElement;
    el.scrollTop = 123;
    el.dispatchEvent(new Event('scroll'));
    second.unmount();
    // 重挂载：数据到货后恢复 123
    const third = render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    act(() => {
      seedStore([todayRow, oldRow]);
    });
    expect((third.container.querySelector('.side-history-list') as HTMLElement).scrollTop).toBe(123);
  });
});

describe('SessionHistory 目标待确认徽标显示契约（批次二百六十一）', () => {
  beforeAll(() => {
    window.matchMedia = ((q: string) => ({
      matches: false, media: q, onchange: null,
      addListener() {}, removeListener() {}, addEventListener() {}, dispatchEvent() { return false; },
    })) as unknown as typeof window.matchMedia;
  });
  afterEach(() => {
    cleanup();
    useSessionStore.setState({ sessions: [], selectedId: null });
  });

  it('身份槽专家名优先（批六四四）：expert_slug 显示专家名，localhost 不再出现', () => {
    const expRow = fixture({ session_id: 's-expx', title: '巡检会话', host: 'localhost', expert_slug: 'workflow/system-patrol', updated_at: new Date().toISOString() });
    seedStore([expRow]);
    const r = render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    // 名册未加载 → 回落尾段 system-patrol（渐进增强语义）；localhost 不出现
    expect(r.container.textContent).toContain('system-patrol');
    expect(r.container.textContent).not.toContain('localhost');
    // tooltip（处理专家 · 目标主机）在 antd 是 hover 懒挂载，jsdom 无 hover 不进 DOM——
    // 内容面靠代码评审与真浏览器走查兜，不在 jsdom 断言。
  });

  it('无专家 + 非本机 host 照旧显示主机名（远程场景连接目标是关键事实）', () => {
    const remote = fixture({ session_id: 's-remote', title: '远程会话', host: 'web-01', updated_at: new Date().toISOString() });
    seedStore([remote]);
    const r = render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    expect(r.container.textContent).toContain('web-01');
  });

  it('终端态待确认位不挂徽标（实弹 sess-1010-akyekwwv：问候会话 succeeded 仍索主机）', () => {
    seedStore([fixture({ session_id: 's-term', title: '你好', status: 'succeeded', target_pending: true, host: '', updated_at: new Date().toISOString() })]);
    const r = render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    expect(r.container.textContent).not.toContain('目标待确认');
  });

  it('非终端态待确认位照旧挂徽标（反问轮中如实显示）', () => {
    seedStore([fixture({ session_id: 's-live', title: '诊断中', status: 'running', target_pending: true, host: '', updated_at: new Date().toISOString() })]);
    const r = render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    expect(r.container.textContent).toContain('目标待确认');
  });
});

describe('SessionHistory 置顶分组（批次六百三十九，ZCode TaskList pinnedTasks 对标）', () => {
  beforeAll(() => {
    window.matchMedia = ((q: string) => ({
      matches: false, media: q, onchange: null,
      addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
      dispatchEvent() { return false; },
    })) as unknown as typeof window.matchMedia;
    Element.prototype.scrollIntoView = vi.fn();
  });
  beforeEach(() => {
    localStorage.clear();
    seedStore([]);
  });
  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it('置顶组在最顶，先于待审批组（「我要盯的」优先于「平台要审的」）', () => {
    seedStore([todayRow, waitingRow]);
    const { container } = render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    // 置顶今天会话 → 进置顶组（每行都有同名置顶钮，须锚定到具体行）
    fireEvent.click(screen.getByText('今晚会话').closest('.history-item')!.querySelector('button[aria-label="置顶会话"]')!);
    const html = container.innerHTML;
    expect(html.indexOf('置顶分组')).toBeGreaterThan(-1);
    expect(html.indexOf('置顶分组')).toBeLessThan(html.indexOf('待审批分组'));
    // 置顶会话不再出现在时间组（不双列）
    const todayGroupRows = container.innerHTML.slice(html.indexOf('今天分组'));
    expect(todayGroupRows).not.toContain('今晚会话');
  });

  it('置顶持久化：写 localStorage，重挂载保持；取消置顶回归时间组', () => {
    seedStore([todayRow, yesterdayRow]);
    const { unmount } = render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    fireEvent.click(screen.getByText('今晚会话').closest('.history-item')!.querySelector('button[aria-label="置顶会话"]')!);
    expect(JSON.parse(localStorage.getItem('bq.console.pinnedSessions')!)).toEqual(['s-today']);
    unmount();
    render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    expect(screen.getByRole('button', { name: /置顶分组/ })).toBeTruthy();
    expect(screen.getByText('今晚会话')).toBeTruthy();
    // 取消置顶 → 回时间组
    fireEvent.click(screen.getByRole('button', { name: '取消置顶' }));
    expect(screen.queryByRole('button', { name: /置顶分组/ })).toBeNull();
    expect(screen.getByRole('button', { name: /今天分组/ })).toBeTruthy();
  });

  it('删除置顶会话同步清表（死引用不脏列表）', async () => {
    localStorage.setItem('bq.console.pinnedSessions', JSON.stringify(['s-old']));
    seedStore([oldRow]);
    render(<AntApp><SessionHistory refresh={() => {}} /></AntApp>);
    expect(screen.getByRole('button', { name: /置顶分组/ })).toBeTruthy();
    // 删除该会话（Popconfirm 确认）
    fireEvent.click(screen.getByRole('button', { name: '删除会话' }));
    fireEvent.click(await screen.findByText(/删\s*除/, { selector: 'button span' }));
    await vi.waitFor(() => {
      expect(JSON.parse(localStorage.getItem('bq.console.pinnedSessions') ?? '[]')).toEqual([]);
    });
    expect(screen.queryByRole('button', { name: /置顶分组/ })).toBeNull();
  });
});
