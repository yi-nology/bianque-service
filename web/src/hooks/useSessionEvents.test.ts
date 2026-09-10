// parseSSEFrame 单测：标准帧 / 多行 data / keepalive 注释与空帧 / CRLF 兼容（归一在上层）。
import { describe, expect, it } from 'vitest';
import { parseSSEFrame } from '../hooks/useSessionEvents';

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
