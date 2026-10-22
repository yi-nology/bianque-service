// @vitest-environment jsdom
// 活动流帧校验单测（批次三百五十八补强）：帧类型收进 IDL（ActivityItemView）后，
// 契约测试钉的是**生产侧**（后端吐出的字节 == IDL 声明）——但本文件是**消费侧**：
// 单靠类型断言 `as ActivityItemView` 对 SSE 帧这种外部输入零运行时保护——
// 后端换字段名 / 反代改响应体，前端仍照常编译、照常渲染，只是内容静默变空
// （断言不校验，多余字段被丢弃、缺失字段变 undefined）。故补 isActivityItem 守卫。
//
// 本组用例钉住「坏帧被丢弃」这一行为（决策点在 onFrame 的校验分支上）：
// ① 缺字段/类型错/非对象的帧一律丢弃，且**不推进游标**（游标推进 = 丢帧后不再补回来）；
// ② 完整帧正常入列。
//
// 变异验证（反向）：把 onFrame 里的 isActivityItem 判据去掉（回到 as 断言）→
// 「坏帧被丢弃」用例必须红。
import { afterEach, describe, expect, it, vi } from 'vitest';
import { renderHook, waitFor } from '@testing-library/react';
import { isActivityItem, useOverviewActivity } from '../hooks/useOverviewActivity';

// 一条完整帧（字段集与 idl/overview.thrift 的 OverviewActivityItemView 对齐）。
function goodFrame(id: number, extra: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    id,
    session_id: 's1',
    type: 'session_created',
    level: 'info',
    title: '标题',
    creator: 'u1',
    created_at: '2026-10-20T12:30:00Z',
    ...extra,
  };
}

// sseResponse 造一条 SSE 流：每帧一个 data 行，帧间空行分隔。
function sseResponse(frames: Array<Record<string, unknown>>): Response {
  const enc = new TextEncoder();
  const body = new ReadableStream<Uint8Array>({
    start(controller) {
      for (const f of frames) {
        controller.enqueue(enc.encode(`event: activity\ndata: ${JSON.stringify(f)}\n\n`));
      }
      controller.close();
    },
  });
  return new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } });
}

describe('isActivityItem 帧形状校验', () => {
  it('完整帧通过', () => {
    expect(isActivityItem(goodFrame(1))).toBe(true);
  });

  it('缺任一必填字段即拒（逐字段钉）', () => {
    for (const k of ['id', 'session_id', 'type', 'level', 'title', 'creator', 'created_at']) {
      const bad = goodFrame(1);
      delete bad[k];
      expect(isActivityItem(bad), `缺 ${k} 应被拒`).toBe(false);
    }
  });

  it('类型错即拒（id 非数字、其余非字符串）', () => {
    expect(isActivityItem(goodFrame(1, { id: '1' }))).toBe(false); // id 字符串化
    expect(isActivityItem(goodFrame(1, { level: 3 }))).toBe(false); // level 数字
    expect(isActivityItem(goodFrame(1, { created_at: 1760000000 }))).toBe(false); // 时间戳数字
  });

  it('非对象（null/数组/原始值）即拒', () => {
    expect(isActivityItem(null)).toBe(false);
    expect(isActivityItem(undefined)).toBe(false);
    expect(isActivityItem('x')).toBe(false);
    expect(isActivityItem(42)).toBe(false);
    expect(isActivityItem([goodFrame(1)])).toBe(false);
  });

  it('多余字段不影响通过（后端加字段时前端不误丢帧）', () => {
    expect(isActivityItem(goodFrame(1, { payload: { a: 1 } }))).toBe(true);
  });
});

describe('useOverviewActivity 坏帧丢弃（决策点在 onFrame 校验分支）', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    localStorage.clear();
  });

  it('坏帧被丢弃、完整帧入列：坏帧不进列表也不推进游标', async () => {
    localStorage.setItem('bianque_token', 't');
    // 坏帧在前（缺 level、created_at 类型错），好帧在后。
    const bad1 = goodFrame(1);
    delete bad1.level;
    const bad2 = goodFrame(2, { created_at: 1760000000 });
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(sseResponse([bad1, bad2, goodFrame(7)])),
    );

    const { result } = renderHook(() => useOverviewActivity(true));

    // 显式给 3s 窗口：waitFor 默认超时 1s，全量并发跑时首帧到达可能超时
    // （AGENTS.md 记的「全量并发负载假红」形态：失败清单漂移+隔离全绿=时序假红）。
    await waitFor(() => expect(result.current.items.length).toBe(1), { timeout: 3000 });
    expect(result.current.items[0]).toMatchObject({ id: 7, session_id: 's1', type: 'session_created' });
    // 坏帧 id（1、2）不得出现在列表里——被丢弃而非半截入列。
    expect(result.current.items.map((i) => i.id)).not.toContain(1);
    expect(result.current.items.map((i) => i.id)).not.toContain(2);
  });

  it('全坏帧：列表恒空且游标不推进（坏帧被丢弃≠被半截接受）', async () => {
    localStorage.setItem('bianque_token', 't');
    const bad = goodFrame(42);
    delete bad.type;
    const urls: string[] = [];
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation((url: string) => {
        urls.push(String(url));
        return Promise.resolve(sseResponse([bad]));
      }),
    );

    const { result } = renderHook(() => useOverviewActivity(true));

    // 列表恒空：坏帧不得入列。
    await waitFor(() => expect(urls.length).toBeGreaterThan(0), { timeout: 3000 });
    expect(result.current.items).toHaveLength(0);
    // 游标不推进：坏帧的 id=42 绝不能成为 after 参数（推进了就等于「已收下这帧」，
    // 断线续传将从 42 之后开始 → 该帧永远补不回来）。
    // 判据打决策点：游标是「丢弃 vs 接受」的唯一可观测差异。
    //
    // 超时显式给 3s：**重连退避是 1s 真实定时器**（useOverviewActivity 的
    // BASE_BACKOFF_MS），而 testing-library 的 waitFor 默认超时**也是 1s**
    // ——两者赛跑，机器负载一高就偶发红（本轮实测：全量并发跑时本条红过两次，
    // 隔离单跑全绿）。**假红比没有这条断言更坏**（团队会开始绕它），
    // 故显式给足窗口，不依赖默认值。
    await waitFor(() => expect(urls.length).toBeGreaterThan(1), { timeout: 3000 }); // 断流后重连
    for (const u of urls) {
      expect(u, '坏帧的 id 不得推进游标').not.toContain('after=42');
    }
  });

  it('心跳等不可解析帧忽略（JSON.parse 失败不抛）', async () => {
    localStorage.setItem('bianque_token', 't');
    const enc = new TextEncoder();
    const body = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(enc.encode('event: keepalive\n\n'));
        controller.enqueue(enc.encode(`event: activity\ndata: ${JSON.stringify(goodFrame(3))}\n\n`));
        controller.close();
      },
    });
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(
        new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } }),
      ),
    );

    const { result } = renderHook(() => useOverviewActivity(true));
    // 显式给 3s 窗口：waitFor 默认超时 1s，全量并发跑时首帧到达可能超时
    // （AGENTS.md 记的「全量并发负载假红」形态：失败清单漂移+隔离全绿=时序假红）。
    await waitFor(() => expect(result.current.items.length).toBe(1), { timeout: 3000 });
    expect(result.current.items[0].id).toBe(3);
  });
});
