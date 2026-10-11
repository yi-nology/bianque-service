// @vitest-environment jsdom
// parseSSEFrame 单测：标准帧 / 多行 data / keepalive 注释与空帧 / CRLF 兼容（归一在上层）。
// backfillEvents 单测（批次一百八十三）：分页翻页至短页、游标推进、单页失败即止——
// 长会话事件超单页 500 时中段审批/报告事件曾在窗口外永不可见。
// hook 级测试（批次二百追加一）：坏 token SSE 401 → 挂起等 token 变更；重新登录
// （setToken 派发事件）→ 游标清零全量回放+重连+事件回流——旧代码 401 永久死连。
import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, renderHook, waitFor } from '@testing-library/react';
import { backfillEvents, parseSSEFrame, useSessionEvents } from '../hooks/useSessionEvents';
import { setToken, TOKEN_CHANGED_EVENT } from '../api/client';
import type { WireEvent } from '../types/domain';

const applyEvent = vi.fn();
const setConnected = vi.fn();
const setReconnectCount = vi.fn();
// 手动重连触发器（批三百）：桩态可变——测试改 tick 后 rerender 驱动效应重跑。
const tickState = { reconnectTick: 0 };
vi.mock('../store/sessionStore', () => ({
  useSessionStore: (selector: (s: unknown) => unknown) =>
    selector({
      applyEvent,
      setConnected,
      setReconnectCount,
      get reconnectTick() {
        return tickState.reconnectTick;
      },
    }),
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

describe('useSessionEvents 401 挂起→重新登录自愈（批次二百追加一）', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    localStorage.clear();
    applyEvent.mockClear();
    setConnected.mockClear();
    setReconnectCount.mockClear();
    tickState.reconnectTick = 0;
  });

  it('坏 token：SSE 401 → 鉴权框弹出且挂起不重试；重新登录 → 游标清零回放+重连+事件回流', async () => {
    localStorage.setItem('bianque_token', 'expired-token');
    const calls: string[] = [];
    const fetchMock = vi.fn().mockImplementation((url: string, _init?: RequestInit) => {
      calls.push(String(url));
      if (String(url).includes('format=json')) {
        return Promise.resolve(new Response(JSON.stringify({ code: 0, data: [] }), { status: 401 }));
      }
      const sseNo = calls.filter((c) => !c.includes('format=json')).length;
      if (sseNo === 1) {
        return Promise.resolve(new Response('denied', { status: 401 }));
      }
      return Promise.resolve(sseResponse([{ type: 'user_input', id: 7 }]));
    });
    vi.stubGlobal('fetch', fetchMock);

    renderHook(() => useSessionEvents('sess-1'));

    // 坏 token：回填 401（静默）+ SSE 401 → 挂起等待 token 变更，不盲目重试
    await waitFor(() => expect(calls.filter((c) => !c.includes('format=json')).length).toBe(1));
    await new Promise((r) => setTimeout(r, 60));
    expect(calls.filter((c) => !c.includes('format=json')).length).toBe(1);
    expect(applyEvent).not.toHaveBeenCalled();

    // 重新登录：setToken 派发变更事件 → 重连 200 + 事件回流
    act(() => {
      setToken('fresh-token');
    });
    await waitFor(() => expect(calls.filter((c) => !c.includes('format=json')).length).toBe(2));
    await waitFor(() =>
      expect(applyEvent).toHaveBeenCalledWith(expect.objectContaining({ id: 7, type: 'user_input' })),
    );
    expect(setConnected).toHaveBeenCalledWith(true);

    // 重连请求：游标清零（after=0）+ 新 token
    const reconnect = fetchMock.mock.calls.filter((c) => !String(c[0]).includes('format=json'))[1];
    expect(String(reconnect[0])).toContain('after=0');
    expect((reconnect[1] as RequestInit).headers).toMatchObject({
      Authorization: 'Bearer fresh-token',
    });
  });

  it('手动重连（批三百）：bump tick 重跑效应现游标续传不清窗 + 重试计数透出', async () => {
    localStorage.setItem('bianque_token', 't');
    const calls: string[] = [];
    const fetchMock = vi.fn().mockImplementation((url: string) => {
      calls.push(String(url));
      if (String(url).includes('format=json')) {
        return Promise.resolve(
          new Response(JSON.stringify({ code: 0, data: [{ id: 7, type: 'tool_call' }] }), { status: 200 }),
        );
      }
      const sseNo = calls.filter((c) => !c.includes('format=json')).length;
      if (sseNo === 1) return Promise.resolve(new Response('oops', { status: 500 })); // 首连失败→退避重试
      return sseResponse([{ type: 'user_input', id: 9 }]); // 手动重连后成功回帧
    });
    vi.stubGlobal('fetch', fetchMock);
    const { rerender } = renderHook(() => useSessionEvents('sess-2'));

    // 首连失败：退避排下一跳 + 重试计数透出（ConnectionChip「已重试 N 次」）
    await waitFor(() => expect(setReconnectCount).toHaveBeenCalledWith(1));

    // 手动重连：tick+1 重跑效应——立即再连（不等 1s 退避），游标续传不清窗
    tickState.reconnectTick = 1;
    rerender();
    await waitFor(() => expect(applyEvent).toHaveBeenCalledWith(expect.objectContaining({ id: 9 })));
    const sseCalls = fetchMock.mock.calls.filter((c) => !String(c[0]).includes('format=json'));
    expect(String(sseCalls[1][0])).toContain('after=7'); // 回填游标 7 跨手动重连续传
    // 连上归零（桩流读完即断会再走一次重试计数——判「曾归零」不判末次）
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
