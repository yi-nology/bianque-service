import { describe, expect, it } from 'vitest';
import type { WireEvent } from '../types/domain';
import { normalizeEvent, payloadOf } from './normalize';

const wire = (over: Partial<WireEvent> = {}): WireEvent => ({
  id: 42,
  type: 'tool_call',
  level: 'info',
  session_id: 's1',
  payload: { agent: 'devops', iteration: 2, tool: 'k8s_get', call_id: 'c1', args: '{}' },
  occurred_at: '2026-11-08T10:00:00Z',
  ...over,
});

describe('normalizeEvent', () => {
  it('typed kind 进 known 桶，载荷原样保留', () => {
    const e = normalizeEvent(wire());
    expect(e.tag).toBe('known');
    if (e.tag !== 'known') return;
    expect(e.kind).toBe('tool_call');
    if (e.kind !== 'tool_call') return; // 判别键收窄（known 桶的判别键是 kind，不是 type）
    expect(e.seq).toBe(42);
    expect(e.payload.tool).toBe('k8s_get');
  });

  it('已知但未类型化的 kind 进 unknown 桶（不猜、不丢）', () => {
    const e = normalizeEvent(wire({ type: 'approval_requested' }));
    expect(e.tag).toBe('unknown');
    if (e.tag !== 'unknown') return;
    expect(e.type).toBe('approval_requested');
    expect(e.raw.id).toBe(42);
  });

  it('完全未知的 type 也进 unknown 桶', () => {
    expect(normalizeEvent(wire({ type: 'brain_delta_from_future' })).tag).toBe('unknown');
  });

  it('缺 occurred_at 时回落 created_at（REST 回填形态）', () => {
    const e = normalizeEvent(wire({ occurred_at: '', created_at: '2026-11-08T09:00:00Z' }));
    expect(e.at).toBe('2026-11-08T09:00:00Z');
  });

  it('payload 缺失归一为空对象（下游不必判 undefined）', () => {
    const e = normalizeEvent(wire({ payload: undefined }));
    expect(e.tag).toBe('known');
    if (e.tag !== 'known') return;
    expect(e.payload).toEqual({});
  });
});

describe('payloadOf', () => {
  it('kind 匹配时返回载荷', () => {
    expect(payloadOf(normalizeEvent(wire()), 'tool_call')?.tool).toBe('k8s_get');
  });

  it('kind 不匹配时返回 undefined（不抛）', () => {
    expect(payloadOf(normalizeEvent(wire()), 'tool_result')).toBeUndefined();
  });

  it('unknown 桶一律 undefined', () => {
    expect(payloadOf(normalizeEvent(wire({ type: 'approval_requested' })), 'tool_call')).toBeUndefined();
  });
});
