// @vitest-environment jsdom
// parseSSEFrame 单测：标准帧 / 多行 data / keepalive 注释与空帧 / CRLF 兼容（归一在上层）。
// backfillEvents 单测（批次一百八十三）：分页翻页至短页、游标推进、单页失败即止。
// hook 级测试：P2 起首屏是「先快照、后订阅」——快照给齐事实与游标，SSE 只补之后的新帧；
// 快照失败退回单页回填 + SSE（不白屏）；401 挂起等重新登录，重登后**重取快照**而非
// after=0 全量回放。
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, renderHook, waitFor } from '@testing-library/react';
import { backfillEvents, parseSSEFrame, useSessionEvents } from '../hooks/useSessionEvents';
import { setToken, TOKEN_CHANGED_EVENT } from '../api/client';
import { getSessionSnapshot, listEventsBefore } from '../api/sessions';
import type { WireEvent } from '../types/domain';

const applyEvent = vi.fn();
const setConnected = vi.fn();
const setReconnectCount = vi.fn();
const hydrateSnapshot = vi.fn();
// 手动重连触发器（批三百）：桩态可变——测试改 tick 后 rerender 驱动效应重跑。
const tickState = { reconnectTick: 0 };
vi.mock('../store/sessionStore', () => ({
  useSessionStore: (selector: (s: unknown) => unknown) =>
    selector({
      applyEvent,
      setConnected,
      setReconnectCount,
      hydrateSnapshot,
      get reconnectTick() {
        return tickState.reconnectTick;
      },
    }),
}));

vi.mock('../api/sessions', () => ({
  getSessionSnapshot: vi.fn(),
  listEventsBefore: vi.fn(),
}));

function sseResponse(frames: Array<{ type: string; id: number }>): Response {
  const enc = new TextEncoder();
  const body = new ReadableStream<Uint8Array>({
    start(controller) {
      for (const f of frames) {
        controller.enqueue(enc.encode(`event: ${f.type}\nid: ${f.id}\ndata: {"id":${f.id}}\n\n`));
      }
      controller.close();
    },
  });
  return new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } });
}

function seqEvents(from: number, count: number): WireEvent[] {
  return Array.from({ length: count }, (_, i) => ({ id: from + i, type: 'step_started' }) as WireEvent);
}

const isSnapshot = (u: string): boolean => u.includes('/snapshot');
const isBackfill = (u: string): boolean => u.includes('format=json');
const isSSE = (u: string): boolean => !isSnapshot(u) && !isBackfill(u);

describe('backfillEvents 分页回填', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('整页翻页至短页：cursor 推进到末页末条，apply 全量', async () => {
    const pages = [seqEvents(1, 500), seqEvents(501, 500), seqEvents(1001, 37)];
    const urls: string[] = [];
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation((url: string) => {
        urls.push(String(url));
        return Promise.resolve({ ok: true, json: () => Promise.resolve({ data: pages[urls.length - 1] }) });
      }),
    );
    const seen: number[] = [];
    const cursor = await backfillEvents('s1', (e) => seen.push(e.id), 0);
    expect(urls.length).toBe(3);
    expect(urls[1]).toContain('after=500');
    expect(urls[2]).toContain('after=1000');
    expect(seen.length).toBe(1037);
    expect(cursor).toBe(1037);
  });

  it('maxPages=1：首屏只补一页（P2 不再 10 页 × 500 条）', async () => {
    let calls = 0;
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation(() => {
        calls += 1;
        return Promise.resolve({ ok: true, json: () => Promise.resolve({ data: seqEvents(1, 500) }) });
      }),
    );
    const cursor = await backfillEvents('s1', () => {}, 0, 1);
    expect(calls).toBe(1);
    expect(cursor).toBe(500);
  });

  it('单页失败即止：已拉到的部分生效，cursor 停在成功页（SSE 续传兜底）', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation((url: string) => {
        if (String(url).includes('after=500')) {
          return Promise.resolve({ ok: false, status: 500 });
        }
        return Promise.resolve({ ok: true, json: () => Promise.resolve({ data: seqEvents(1, 500) }) });
      }),
    );
    const seen: number[] = [];
    const cursor = await backfillEvents('s1', (e) => seen.push(e.id), 0);
    expect(seen.length).toBe(500);
    expect(cursor).toBe(500);
  });

  it('首页即短页（小会话）：单请求收尾', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({ ok: true, json: () => Promise.resolve({ data: seqEvents(1, 3) }) }),
    );
    const cursor = await backfillEvents('s1', () => {}, 0);
    expect(cursor).toBe(3);
  });
});

describe('parseSSEFrame', () => {
  it('标准事件帧：event + data', () => {
    expect(parseSSEFrame('event: step_started\ndata: {"id":1}')).toEqual({
      type: 'step_started',
      data: '{"id":1}',
    });
  });

  it('缺 event 头默认 message；多行 data 以换行拼接；data 前导空格剥离', () => {
    expect(parseSSEFrame('data: line1\ndata:line2')).toEqual({ type: 'message', data: 'line1\nline2' });
  });

  it('keepalive（无 data）与注释帧返回 null', () => {
    expect(parseSSEFrame('event: keepalive')).toBeNull();
    expect(parseSSEFrame(': ping')).toBeNull();
    expect(parseSSEFrame('')).toBeNull();
  });

  it('id:/retry: 行忽略（游标取 JSON payload 的 id）', () => {
    expect(parseSSEFrame('id: 42\nevent: llm_usage\ndata: {"id":42}')).toEqual({
      type: 'llm_usage',
      data: '{"id":42}',
    });
  });
});

describe('useSessionEvents 首屏：先快照后订阅（P2）', () => {
  beforeEach(() => {
    // 缺省无历史可补：各用例按需覆写（批次623 起首屏会在 last_event_id>0 时补最近一页）
    vi.mocked(listEventsBefore).mockResolvedValue([]);
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    localStorage.clear();
    applyEvent.mockClear();
    setConnected.mockClear();
    setReconnectCount.mockClear();
    hydrateSnapshot.mockClear();
    vi.mocked(getSessionSnapshot).mockReset();
    vi.mocked(listEventsBefore).mockReset();
    tickState.reconnectTick = 0;
  });

  it('首屏 snapshot + 最近一页历史（before=last_event_id+1）+ SSE(after=last_event_id)', async () => {
    localStorage.setItem('bianque_token', 't');
    vi.mocked(getSessionSnapshot).mockResolvedValue({
      session: { session_id: 'sess-1' }, steps: [], approvals: [], last_event_id: 4200,
    } as never);
    // 历史页含用户气泡锚点：刷新后对话面能恢复「我说过什么」
    vi.mocked(listEventsBefore).mockResolvedValue([
      { id: 4199, type: 'user_input', payload: { text: '第一轮' } } as never,
      { id: 4200, type: 'session_finished', payload: { status: 'succeeded' } } as never,
    ]);
    const calls: string[] = [];
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation((url: string) => {
        calls.push(String(url));
        return Promise.resolve(sseResponse([{ type: 'user_input', id: 4201 }]));
      }),
    );

    renderHook(() => useSessionEvents('sess-1'));

    await waitFor(() => expect(applyEvent).toHaveBeenCalledWith(expect.objectContaining({ id: 4201 })));
    expect(getSessionSnapshot).toHaveBeenCalledWith('sess-1');
    expect(hydrateSnapshot).toHaveBeenCalledTimes(1);
    // 历史回填：只补游标之前最近一页，游标不倒退
    expect(listEventsBefore).toHaveBeenCalledWith('sess-1', 4201, 500);
    await waitFor(() => expect(applyEvent).toHaveBeenCalledWith(expect.objectContaining({ id: 4199 })));
    const sse = calls.filter(isSSE);
    expect(sse.length).toBe(1);
    expect(sse[0]).toContain('after=4200');
    expect(calls.filter(isBackfill)).toEqual([]);
  });

  it('空会话（last_event_id=0）：不拉 before 历史，退回 after=0 单页回填', async () => {
    localStorage.setItem('bianque_token', 't');
    vi.mocked(getSessionSnapshot).mockResolvedValue({
      session: { session_id: 'sess-1' }, steps: [], approvals: [], last_event_id: 0,
    } as never);
    const calls: string[] = [];
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation((url: string) => {
        calls.push(String(url));
        if (isBackfill(String(url))) {
          return Promise.resolve(new Response(JSON.stringify({ code: 0, data: seqEvents(1, 2) }), { status: 200 }));
        }
        return Promise.resolve(sseResponse([{ type: 'session_created', id: 3 }]));
      }),
    );

    renderHook(() => useSessionEvents('sess-1'));

    await waitFor(() => expect(applyEvent).toHaveBeenCalledWith(expect.objectContaining({ id: 3 })));
    expect(listEventsBefore).not.toHaveBeenCalled();
    const backfills = calls.filter(isBackfill);
    expect(backfills.length).toBe(1);
    expect(backfills[0]).toContain('after=0');
  });

  it('快照失败退化成旧行为：补一页（≤500）+ SSE after=游标，不白屏', async () => {
    localStorage.setItem('bianque_token', 't');
    vi.mocked(getSessionSnapshot).mockRejectedValue(new Error('boom'));
    const calls: string[] = [];
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation((url: string) => {
        calls.push(String(url));
        if (isBackfill(String(url))) {
          return Promise.resolve(new Response(JSON.stringify({ code: 0, data: seqEvents(1, 300) }), { status: 200 }));
        }
        return Promise.resolve(sseResponse([{ type: 'user_input', id: 301 }]));
      }),
    );

    renderHook(() => useSessionEvents('sess-1'));

    await waitFor(() => expect(applyEvent).toHaveBeenCalledWith(expect.objectContaining({ id: 301 })));
    const backfills = calls.filter(isBackfill);
    expect(backfills.length).toBe(1); // 只补一页，不翻 10 页
    expect(backfills[0]).toContain('after=0');
    expect(calls.filter(isSSE)[0]).toContain('after=300');
  });

  it('401：挂起等重新登录；重登后**重取快照**而不是 after=0 全量回放', async () => {
    localStorage.setItem('bianque_token', 'expired-token');
    vi.mocked(getSessionSnapshot).mockResolvedValue({
      session: { session_id: 'sess-1' }, steps: [], approvals: [], last_event_id: 7,
    } as never);
    const calls: string[] = [];
    const fetchMock = vi.fn().mockImplementation((url: string) => {
      calls.push(String(url));
      const sseNo = calls.filter((c) => isSSE(c)).length;
      if (sseNo === 1) return Promise.resolve(new Response('denied', { status: 401 }));
      return Promise.resolve(sseResponse([{ type: 'user_input', id: 8 }]));
    });
    vi.stubGlobal('fetch', fetchMock);

    renderHook(() => useSessionEvents('sess-1'));

    // 坏 token：SSE 401 → 挂起等待 token 变更，不盲目重试
    await waitFor(() => expect(calls.filter(isSSE).length).toBe(1));
    await new Promise((r) => setTimeout(r, 60));
    expect(calls.filter(isSSE).length).toBe(1);
    expect(applyEvent).not.toHaveBeenCalled();

    act(() => {
      setToken('fresh-token');
    });
    await waitFor(() => expect(applyEvent).toHaveBeenCalledWith(expect.objectContaining({ id: 8 })));
    // 重登后重取快照（而非把游标清零后全量回放历史）
    expect(getSessionSnapshot).toHaveBeenCalledTimes(2);
    expect(hydrateSnapshot).toHaveBeenCalledTimes(2);
    const reconnect = fetchMock.mock.calls.filter((c) => isSSE(String(c[0])))[1];
    expect(String(reconnect[0])).toContain('after=7');
    expect((reconnect[1] as RequestInit).headers).toMatchObject({ Authorization: 'Bearer fresh-token' });
  });

  it('手动重连（批三百）：bump tick 重跑效应，游标续传不清窗 + 重试计数透出', async () => {
    localStorage.setItem('bianque_token', 't');
    vi.mocked(getSessionSnapshot).mockResolvedValue({
      session: { session_id: 'sess-2' }, steps: [], approvals: [], last_event_id: 7,
    } as never);
    const calls: string[] = [];
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation((url: string) => {
        calls.push(String(url));
        const sseNo = calls.filter((c) => isSSE(c)).length;
        if (sseNo === 1) return Promise.resolve(new Response('oops', { status: 500 })); // 首连失败→退避重试
        return sseResponse([{ type: 'user_input', id: 9 }]);
      }),
    );
    const { rerender } = renderHook(() => useSessionEvents('sess-2'));

    await waitFor(() => expect(setReconnectCount).toHaveBeenCalledWith(1));

    tickState.reconnectTick = 1;
    rerender();
    await waitFor(() => expect(applyEvent).toHaveBeenCalledWith(expect.objectContaining({ id: 9 })));
    const sseCalls = calls.filter(isSSE);
    expect(sseCalls[1]).toContain('after=7'); // 快照游标跨手动重连续传
    expect(setReconnectCount).toHaveBeenCalledWith(0);
  });

  it('setToken 等值/同值写不派发变更事件（等值写不触发无谓重连）', () => {
    localStorage.setItem('bianque_token', 'same');
    let fired = 0;
    const on = (): void => {
      fired += 1;
    };
    window.addEventListener(TOKEN_CHANGED_EVENT, on);
    try {
      setToken('same');
      expect(fired).toBe(0);
      setToken('changed');
      expect(fired).toBe(1);
    } finally {
      window.removeEventListener(TOKEN_CHANGED_EVENT, on);
    }
  });
});
