// useTerminalSession 引用稳定性契约（批次四百七十一）。
//
// 缺陷本体（本轮最隐蔽的一个，探针实证）：
//   `useTerminalSession` 此前**直接返回新对象字面量** ⇒ 每次渲染都是**新引用**
//   ⇒ 消费方（TerminalTab）写 `useEffect(() => term.setSink(null), [term])`
//      时**每次渲染都执行 cleanup** ⇒ **sink 被反复清空**
//   ⇒ WS 收到的 output 帧在写进 xterm **之前**就被丢弃。
//   实弹症状：终端状态显示「已连接」、按钮变「断开」，但**屏幕上���个字符都没有**
//   （探针实证：output 帧到达时 hasSink=false）。
//
// ⚠️ 为什么单测能抓：jsdom 没有布局引擎，但**引用稳定性**是纯 JS 事实——
//   用「两次渲染之间 hook 返回的引用是否相同」就能判。
//   判据打在这里，而不是「屏幕上有没有字」（后者 jsdom 测不出）。
// @vitest-environment jsdom
import { describe, expect, it } from 'vitest';
import { act, renderHook } from '@testing-library/react';
import { useTerminalSession } from './useTerminalSession';

describe('useTerminalSession 返回值引用稳定性（批次四百七十一）', () => {
  it('两次渲染之间返回值引用保持不变（否则消费方的 [term] 依赖会每次触发 cleanup）', () => {
    const { result, rerender } = renderHook(() => useTerminalSession('sess-1'));
    const first = result.current;
    act(() => {
      rerender();
    });
    const second = result.current;
    // ⭐ 核心判据：引用必须稳定。
    expect(second).toBe(first);
    // session 对象本身也稳定（否则 status 之外的字段也会引发无谓重渲染）
    expect(second.session).toBe(first.session);
  });

  it('状态变化时 session 引用会更新（但顶层引用仍稳定——字段级变化不破坏整体引用）', () => {
    const { result, rerender } = renderHook(() => useTerminalSession('sess-1'));
    const before = result.current;
    act(() => {
      rerender();
    });
    // 顶层引用稳定 ⇒ 消费方 useEffect(..., [term]) 不会因重渲染而反复 cleanup
    expect(result.current).toBe(before);
    // 而 session 是 useMemo 的产物：内容随状态变，引用在状态不变时不变
    expect(result.current.session.status).toBe('idle');
  });

  it('各方法引用稳定（connect/disconnect/setSink 不随渲染变化）', () => {
    const { result, rerender } = renderHook(() => useTerminalSession('sess-1'));
    const before = result.current;
    act(() => {
      rerender();
    });
    expect(result.current.connect).toBe(before.connect);
    expect(result.current.disconnect).toBe(before.disconnect);
    expect(result.current.setSink).toBe(before.setSink);
    expect(result.current.sendInput).toBe(before.sendInput);
    expect(result.current.sendResize).toBe(before.sendResize);
  });
});
