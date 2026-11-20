// 脏卸载确认（批620）：dirty 时 beforeunload 被 preventDefault；干净/卸载后不拦截。
// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, renderHook } from '@testing-library/react';
import { useDirtyBeforeUnload } from './useDirtyBeforeUnload';

afterEach(cleanup);

describe('useDirtyBeforeUnload', () => {
  it('dirty：beforeunload 被取消；干净或卸载后不拦', () => {
    const { unmount } = renderHook(() => useDirtyBeforeUnload(true));
    const ev = new Event('beforeunload', { cancelable: true });
    expect(window.dispatchEvent(ev)).toBe(false); // preventDefault ⇒ dispatchEvent 返回 false
    unmount();

    const ev2 = new Event('beforeunload', { cancelable: true });
    expect(window.dispatchEvent(ev2)).toBe(true); // 已卸载，无人拦截

    const clean = renderHook(() => useDirtyBeforeUnload(false));
    const ev3 = new Event('beforeunload', { cancelable: true });
    expect(window.dispatchEvent(ev3)).toBe(true);
    clean.unmount();
  });
});
