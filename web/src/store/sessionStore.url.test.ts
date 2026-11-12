// 选中即写 URL（D1 根因回归钉，2026-11-12 实弹分叉不跳）：`#/sessions/<id>` 此前唯一
// 写点在 assetNavStore.openSession —— 裸调 selectSession 的入口（分叉、直发建会话、
// CreateSessionModal、ShareView、ExpertsView、ChainsView）全漏写 ⇒ 详情在渲染、URL 停在
// #/sessions 或**源会话**，刷新即回旧会话、分享链接指错对象。修复=写点收进 selectSession
// 单源（谁选中谁写 URL），本文件钉住五个行为面：新建/切换/清选/同 id 幂等/回环安全。
// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { useSessionStore } from './sessionStore';

function setHash(h: string) {
  window.history.replaceState(null, '', h);
}

describe('sessionStore 选中即写 URL（D1 回归钉）', () => {
  beforeEach(() => {
    setHash('#/sessions');
    useSessionStore.setState({ selectedId: null, session: null, detailError: false });
  });

  it('直发建会话（从 #/sessions 选中）⇒ URL 落到 #/sessions/<id>', () => {
    useSessionStore.getState().selectSession('sess-new');
    expect(window.location.hash).toBe('#/sessions/sess-new');
    expect(useSessionStore.getState().selectedId).toBe('sess-new');
  });

  it('从源会话切到分叉会话 ⇒ URL 跟到新 id（分叉实弹：URL 曾恒停源会话）', () => {
    setHash('#/sessions/sess-src');
    useSessionStore.setState({ selectedId: 'sess-src' });
    useSessionStore.getState().selectSession('sess-fork');
    expect(window.location.hash).toBe('#/sessions/sess-fork');
    expect(useSessionStore.getState().selectedId).toBe('sess-fork');
  });

  it('清选（null）⇒ URL 回 #/sessions（回列表页语义）', () => {
    setHash('#/sessions/sess-x');
    useSessionStore.setState({ selectedId: 'sess-x' });
    useSessionStore.getState().selectSession(null);
    expect(window.location.hash).toBe('#/sessions');
    expect(useSessionStore.getState().selectedId).toBeNull();
  });

  it('同 id 重选（深链/列表回跳）⇒ URL 已一致时零重复写（幂等，replaceState 不再调）', () => {
    setHash('#/sessions/s1');
    useSessionStore.setState({ selectedId: 's1' });
    const spy = vi.spyOn(window.history, 'replaceState');
    useSessionStore.getState().selectSession('s1');
    expect(window.location.hash).toBe('#/sessions/s1');
    expect(spy).not.toHaveBeenCalled();
    spy.mockRestore();
  });

  it('写 URL 只走 replaceState：全程不触发 hashchange（防回环——App 深链 handler 不会反向再选一次）', () => {
    let changes = 0;
    const inc = () => { changes += 1; };
    window.addEventListener('hashchange', inc);
    useSessionStore.getState().selectSession('sess-loop');
    useSessionStore.getState().selectSession(null);
    window.removeEventListener('hashchange', inc);
    expect(changes).toBe(0);
    expect(window.location.hash).toBe('#/sessions');
  });
});
