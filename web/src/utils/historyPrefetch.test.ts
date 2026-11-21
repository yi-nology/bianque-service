// 历史分页预取判据测试（批次六百四十一）。
import { describe, expect, it } from 'vitest';
import { PREFETCH_VIEWPORTS, shouldPrefetchEarlier } from './historyPrefetch';

describe('shouldPrefetchEarlier 判据', () => {
  const ok = { hasMore: true, loading: false, exhausted: false };

  it('阈值：前 2 个视口高度内触发，之外不触发', () => {
    expect(shouldPrefetchEarlier(199, 100, ok)).toBe(true); // 2×100=200 阈值内
    expect(shouldPrefetchEarlier(200, 100, ok)).toBe(false); // 恰在阈值=不触发
    expect(shouldPrefetchEarlier(199, 100, ok)).toBe(true);
    expect(PREFETCH_VIEWPORTS).toBe(2);
  });

  it('前提面：无缺段/加载中/已耗尽/零高容器都不触发', () => {
    expect(shouldPrefetchEarlier(0, 100, { hasMore: false, loading: false, exhausted: false })).toBe(false);
    expect(shouldPrefetchEarlier(0, 100, { ...ok, loading: true })).toBe(false);
    expect(shouldPrefetchEarlier(0, 100, { ...ok, exhausted: true })).toBe(false);
    expect(shouldPrefetchEarlier(0, 0, ok)).toBe(false);
  });
});
