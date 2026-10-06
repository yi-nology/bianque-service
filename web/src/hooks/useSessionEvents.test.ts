// parseSSEFrame 单测：标准帧 / 多行 data / keepalive 注释与空帧 / CRLF 兼容（归一在上层）。
// backfillEvents 单测（批次一百八十三）：分页翻页至短页、游标推进、单页失败即止——
// 长会话事件超单页 500 时中段审批/报告事件曾在窗口外永不可见。
import { afterEach, describe, expect, it, vi } from 'vitest';
import { backfillEvents, parseSSEFrame } from '../hooks/useSessionEvents';
import type { WireEvent } from '../types/domain';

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
