import { describe, expect, it } from 'vitest';
import { EVENT_KINDS } from './eventkinds';
import { TYPED_KINDS, isTypedKind } from './events';

describe('事件类型词汇表一致性', () => {
  it('每个 typed kind 都在生成词表里（写错 kind 名会静默落 unknown 桶）', () => {
    const kinds = new Set<string>(EVENT_KINDS);
    const orphans = TYPED_KINDS.filter((k) => !kinds.has(k));
    expect(orphans).toEqual([]);
  });

  it('typed kind 不得重复', () => {
    expect(new Set(TYPED_KINDS).size).toBe(TYPED_KINDS.length);
  });

  it('P1 的 typed 面锁定为 7 类（新增必须先在此改数：防止悄悄漏迁）', () => {
    expect(TYPED_KINDS.length).toBe(7);
  });

  it('isTypedKind 只认已登记的三类形态', () => {
    expect(isTypedKind('tool_result')).toBe(true);
    expect(isTypedKind('approval_requested')).toBe(false);
    expect(isTypedKind('brain_delta_from_future')).toBe(false);
  });
});
