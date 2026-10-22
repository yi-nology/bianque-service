// pageHeaderStore 判据（jsdom）：页面标题行动作槽的**单写者**语义。
//
// 槽位是「视图 → 标题行」的单向通道（octop PageShell 的 actions/pathTabs 槽）。
// 关键纪律：**卸载顺序不保证** ⇒ 靠 owner 令牌而不是靠时序——
// 后挂载视图的清理**不能**抹掉先挂载视图刚发的内容（否则「谁最后说话谁赢」变成
// 「谁最后走谁赢」，先发的内容被后来的清理误伤）。
//
// 本判据只验**槽位归属语义**（谁的内容、谁能清）——不验渲染（渲染在标题行组件面）。
// 故用字符串占位（ReactNode 合法形态）而不写 JSX（本文件是 .ts）。
import { beforeEach, describe, expect, it } from 'vitest';
import { usePageHeaderStore } from './pageHeaderStore';

beforeEach(() => {
  usePageHeaderStore.setState({ actions: null, owner: null });
});

describe('pageHeaderStore', () => {
  it('同 owner 覆盖发布', () => {
    usePageHeaderStore.getState().publish('a', 'A1');
    usePageHeaderStore.getState().publish('a', 'A2');
    expect(usePageHeaderStore.getState().owner).toBe('a');
    expect(usePageHeaderStore.getState().actions).toBe('A2');
  });

  it('不同 owner 不抢槽（已发布的归先到者）', () => {
    usePageHeaderStore.getState().publish('a', 'A');
    usePageHeaderStore.getState().publish('b', 'B');
    expect(usePageHeaderStore.getState().owner).toBe('a');
    expect(usePageHeaderStore.getState().actions).toBe('A');
  });

  it('清理只清自己那份（别人的发布不被误伤）', () => {
    usePageHeaderStore.getState().publish('a', 'A');
    usePageHeaderStore.getState().publish('b', 'B'); // 被拒（槽位归 a）
    usePageHeaderStore.getState().clear('b'); // b 无权清理
    expect(usePageHeaderStore.getState().actions).toBe('A');
    expect(usePageHeaderStore.getState().owner).toBe('a');
  });

  it('owner 清理自己的发布 ⇒ 槽位空出（后续视图可再发布）', () => {
    usePageHeaderStore.getState().publish('a', 'A');
    usePageHeaderStore.getState().clear('a');
    expect(usePageHeaderStore.getState().actions).toBeNull();
    expect(usePageHeaderStore.getState().owner).toBeNull();
    // 槽位空出后，别人可以发布
    usePageHeaderStore.getState().publish('b', 'B');
    expect(usePageHeaderStore.getState().owner).toBe('b');
  });
});
