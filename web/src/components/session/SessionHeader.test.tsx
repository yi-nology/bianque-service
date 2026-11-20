// @vitest-environment jsdom
// 会话头部「分叉」入口（批次五百五十六 A；批次623 收进「更多」菜单）——三条判据：
// ① 写面才给入口：只读面（分享页 readonly）**不给**。后端 blockedShareReader 同样
//    拒写分享 token（分叉是写面：新会话烧额度，分享语义只读）⇒ 前后端同口径。
// ② 分叉烧额度 ⇒ 二次确认后才真发（点菜单项只开确认框）。
// ③ 成功后跳新会话：回调里不能调 hook ⇒ useSessionStore.getState().selectSession(id)。
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { SessionHeader } from './SessionHeader';
import { ShareView } from './ShareView';
import { useSessionStore } from '../../store/sessionStore';
import { forkSession } from '../../api/sessions';
import type { SessionView } from '../../types/api';

vi.mock('../../api/sessions', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../api/sessions')>();
  return {
    ...actual,
    // 被测主体：分叉。
    forkSession: vi.fn(async () => ({ session_id: 'sess-new', case_id: 'C-new' })),
    // 以下为「不打真网」的静默桩：挂载（模型清单/团队名册）与跳会话（详情）会发请求。
    getSession: vi.fn(async (id: string) => ({
      session: { ...sessionFixture, session_id: id, case_id: `C-${id}` },
      steps: [],
    })),
    listModels: vi.fn(async () => ({ items: [] })),
    listSessions: vi.fn(async () => ({ sessions: [] })),
    resolveSessionShare: vi.fn(async () => ({ token: 'tok', session_id: 'sess-1', share_token: '' })),
  };
});

vi.mock('../../api/teams', () => ({
  listTeams: vi.fn(async () => ({ items: [] })),
  myTeams: vi.fn(async () => ({ slugs: [] })),
}));

vi.mock('../../api/reports', () => ({
  getCaseReport: vi.fn(async () => ''),
}));

// SSE 订阅在 jsdom 里连真网——分享页用得上，直接掐掉（只读页本无事件流可看）。
vi.mock('../../hooks/useSessionEvents', () => ({
  useSessionEvents: vi.fn(),
}));

const sessionFixture: SessionView = {
  session_id: 'sess-1',
  case_id: 'C-1',
  owner: 'someone-else',
  entry: '',
  host: 'localhost',
  status: 'failed',
  current_step: '',
  title: '示例会话',
  final_report: '',
  trace_id: '',
  prompt_tokens: 0,
  completion_tokens: 0,
  llm_calls: 0,
  cost_usd: 0,
  pinned_expert: '',
  policy_mode: 'confirm',
  thinking: 'auto',
  auto_continues: 0,
  goal_status: '',
  goal_iteration: 0,
  cluster: '',
  goal_next_action: '',
  memory_summary: '',
  memory_pendings: 0,
  conv_mode: 'auto',
  target_pending: false,
  pending_question: '',
  pending_options: '',
  custom_instruction: '',
};

function renderHeader(readonly = false) {
  return render(
    <AntApp>
      <SessionHeader session={sessionFixture} readonly={readonly} />
    </AntApp>,
  );
}

describe('SessionHeader 分叉入口', () => {
  beforeEach(() => {
    vi.mocked(forkSession).mockResolvedValue({ session_id: 'sess-new', case_id: 'C-new' });
    useSessionStore.setState({ selectedId: null, session: null, steps: [] });
    // D1 复验前置：重置 URL——不重置则上一用例留下的 #/sessions/sess-new 会让
    // 「分叉后 hash=新 id」断言同值恒真（假绿）。
    window.history.replaceState(null, '', '#/sessions');
  });

  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it('写面有分叉入口：二次确认后调 forkSession 并跳新会话', async () => {
    renderHeader();
    // 批次623：分叉收进「更多」菜单——先开菜单，再点菜单项。
    fireEvent.click(screen.getByRole('button', { name: '更多操作' }));
    const item = await screen.findByRole('menuitem', { name: /分叉会话/ });
    expect(item).toBeTruthy();

    // 分叉烧额度 ⇒ 点菜单项只开确认框，不发请求。
    fireEvent.click(item);
    expect(await screen.findByText('确认分叉')).toBeTruthy();
    expect(forkSession).not.toHaveBeenCalled();

    // 确认后才真发。
    fireEvent.click(screen.getByText('确认分叉'));
    await waitFor(() => expect(forkSession).toHaveBeenCalledWith('sess-1'));
    // 成功后跳新会话（回调里不能调 hook ⇒ 走 store 快照）。
    await waitFor(() => expect(useSessionStore.getState().selectedId).toBe('sess-new'));
    // D1 终点断言（2026-11-13 真机复验的组件级替代）：跳新会话必须**落到 URL**——
    // 只切 store 不写 hash 即 D1 本体（实弹：POST /fork 200、新会话已建、URL 恒源会话，
    // 刷新回旧会话）。本断言走真 store 真 selectSession ⇒ 钉住「跳=store+URL 双落」。
    expect(window.location.hash).toBe('#/sessions/sess-new');
  });

  it('只读形态不给分叉入口（readonly 门控）', () => {
    renderHeader(true);
    expect(screen.queryByRole('button', { name: '更多操作' })).toBeNull();
    expect(screen.queryByRole('button', { name: /分叉/ })).toBeNull();
  });

  it('分享页不出现分叉入口（后端也会拒写，前端也不应给）', async () => {
    render(
      <AntApp>
        <ShareView token="tok" />
      </AntApp>,
    );
    // 先确认会话头**真的渲染了**——否则「找不到分叉按钮」是假绿（分享页没会话时不渲染头）。
    await waitFor(() => expect(screen.getByText('示例会话')).toBeTruthy());
    expect(screen.queryByRole('button', { name: /分叉/ })).toBeNull();
  });
});
