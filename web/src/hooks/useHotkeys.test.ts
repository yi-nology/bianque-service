// 键盘快捷键注册中心单测（批次二百九十九）：注册触发/skipInputs 让位/作用域闸/
// 卸载注销/冲突告警后注册者胜/listHotkeys 发现性数据源/Mod 泛化组合/多键注册。
// @vitest-environment jsdom
import { renderHook } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { listHotkeys, useHotkeys, type Hotkey } from './useHotkeys';

function keydown(init: Partial<KeyboardEventInit> & { key: string }, target?: EventTarget): void {
  const ev = new KeyboardEvent('keydown', { cancelable: true, ...init });
  if (target) {
    Object.defineProperty(ev, 'target', { value: target });
  }
  window.dispatchEvent(ev);
}

afterEach(() => {
  // 每例 unmount 后 registry 清空由 effect cleanup 保证；listener 常驻无害。
  vi.restoreAllMocks();
});

describe('useHotkeys', () => {
  it('注册触发与卸载注销', () => {
    const hit = vi.fn();
    const hk: Hotkey = { id: 'T1', keys: ['/'], desc: '聚焦过滤', handler: hit };
    const { unmount } = renderHook(() => useHotkeys(hk));
    keydown({ key: '/' });
    expect(hit).toHaveBeenCalledTimes(1);
    unmount();
    keydown({ key: '/' });
    expect(hit).toHaveBeenCalledTimes(1); // 卸载后不再触发
  });

  it('skipInputs 让位（缺省 true；显式 false=输入内也触发）', () => {
    const hit = vi.fn();
    const input = document.createElement('input');
    renderHook(() => useHotkeys({ id: 'T2', keys: ['/'], desc: 'd', handler: hit }));
    keydown({ key: '/' }, input);
    expect(hit).not.toHaveBeenCalled();

    const hit2 = vi.fn();
    renderHook(() => useHotkeys({ id: 'T3', keys: ['mod+k'], desc: 'd', handler: hit2, skipInputs: false }));
    keydown({ key: 'k', metaKey: true }, input);
    expect(hit2).toHaveBeenCalledTimes(1);
  });

  it('作用域闸 when 返回 false 不触发', () => {
    const hit = vi.fn();
    let open = false;
    renderHook(() => useHotkeys({ id: 'T4', keys: ['delete'], desc: 'd', handler: hit, when: () => open }));
    keydown({ key: 'Delete' });
    expect(hit).not.toHaveBeenCalled();
    open = true;
    keydown({ key: 'Delete' });
    expect(hit).toHaveBeenCalledTimes(1);
  });

  it('冲突后注册者胜 + console.warn 定位两方', () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
    const first = vi.fn();
    const second = vi.fn();
    const { unmount: u1 } = renderHook(() => useHotkeys({ id: 'A', keys: ['escape'], desc: 'd', handler: first }));
    renderHook(() => useHotkeys({ id: 'B', keys: ['escape'], desc: 'd', handler: second }));
    keydown({ key: 'Escape' });
    expect(first).not.toHaveBeenCalled();
    expect(second).toHaveBeenCalledTimes(1);
    expect(warn).toHaveBeenCalledWith(expect.stringContaining('A → B'));
    u1();
  });

  it('listHotkeys 汇集在册项（发现性数据源）', () => {
    renderHook(() =>
      useHotkeys({ id: 'L1', keys: ['/'], desc: '聚焦过滤框', handler: () => {} }, { id: 'L2', keys: ['mod+k'], desc: '命令面板', handler: () => {} }),
    );
    const list = listHotkeys();
    const descs = list.map((h) => h.desc);
    expect(descs).toContain('聚焦过滤框');
    expect(descs).toContain('命令面板');
  });

  it('Mod+<key> 泛化组合（批二百九十九追一）：⌘/Ctrl 双适配，Alt 混入不触发', () => {
    const hit = vi.fn();
    renderHook(() => useHotkeys({ id: 'M1', keys: ['mod+f'], desc: 'd', handler: hit }));
    keydown({ key: 'f', metaKey: true });
    keydown({ key: 'F', ctrlKey: true });
    expect(hit).toHaveBeenCalledTimes(2);
    keydown({ key: 'f', metaKey: true, altKey: true });
    expect(hit).toHaveBeenCalledTimes(2);
  });

  it('多键一注册任一命中即触发（回放 ←/→/空格形态）', () => {
    const hit = vi.fn();
    renderHook(() => useHotkeys({ id: 'M2', keys: ['ArrowLeft', 'ArrowRight', ' '], desc: 'd', handler: hit }));
    keydown({ key: 'ArrowRight' });
    keydown({ key: ' ' });
    keydown({ key: 'ArrowDown' }); // 不在册不触发
    expect(hit).toHaveBeenCalledTimes(2);
  });
});
