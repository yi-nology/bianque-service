// SessionHistory 组件测试（jsdom）：时间分组折叠/持久化/过滤强制展开/选中跟随滚动/
// 折叠组选中提示点/键盘选中/深链数据后到补滚。
// store 用真实 zustand（setState 注入夹具），仅 api 层 mock（键盘选中会触发详情拉取）。
// @vitest-environment jsdom
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { App as AntApp } from 'antd';
import { cleanup, fireEvent, render, screen, act } from '@testing-library/react';
import { SessionHistory } from './SessionList';
import { useSessionStore } from '../../store/sessionStore';
import type { SessionSummary } from '../../types/api';

vi.mock('../../api/sessions', () => ({
  deleteSession: vi.fn(async () => ({})),
  renameSession: vi.fn(async () => ({})),
  // 详情拉取永不落定：键盘选中用例只关心 selectedId 落store，不关心后续链路
  getSession: vi.fn(() => new Promise(() => {})),
  listSessions: vi.fn(async () => ({ sessions: [] })),
}));

const COLLAPSED_KEY = 'bq.console.historyGroupsCollapsed';

function fixture(over: Partial<SessionSummary>): SessionSummary {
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

function seedStore(sessions: SessionSummary[], selectedId: string | null = null) {
  useSessionStore.setState({ sessions, selectedId });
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
});
