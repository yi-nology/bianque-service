// 页面标题行动作槽（octop PageShell 的 actions / pathTabs 槽）。
//
// # 为什么需要这个通道
//
// octop 的桌面端**没有全局顶栏**，页头就是「标题 + 右侧动作区」一行：标题左，
// pathTabs（页面内 Tab 切换器）与页面动作右。扁鹊此前 Tab 切换器长在**内容区里**
// （工作流页的「工作流/定时任务/运行」压在内容顶上）⇒ 与 octop 的层级差一截，
// 且内容区多占一行。
//
// ⇒ 视图把自己的头部动作**发布**到标题行渲染（视图在内容区，标题行在上层）。
// 用 store 而不是 props/context：标题行与视图不是父子关系（兄弟），
// 且视图可能在标题行之外被单独挂载（共享路由）。
//
// # 单写者约束
//
// 同一时刻只有一个视图可见 ⇒ 槽位天然单写者；但**卸载顺序**不保证 ⇒ 用 owner 令牌：
// 视图发布时带自己的令牌，清理时只清自己那份（否则后挂载视图的清理会抹掉
// 先挂载视图刚发的内容——「谁最后说话谁赢」得靠令牌而不是靠时序）。
import { create } from 'zustand';
import type { ReactNode } from 'react';

interface PageHeaderState {
  actions: ReactNode | null;
  owner: string | null;
  /** 发布：owner 相同则覆盖；owner 不同则**忽略**（不抢别人的槽）。 */
  publish: (owner: string, actions: ReactNode | null) => void;
  /** 清理：只清自己发布的那份。 */
  clear: (owner: string) => void;
}

export const usePageHeaderStore = create<PageHeaderState>((set, get) => ({
  actions: null,
  owner: null,
  publish: (owner, actions) => {
    const cur = get();
    // 同 owner 覆盖；空 owner 恒可写（槽位空着时的首个发布者）。
    if (cur.owner && cur.owner !== owner) return;
    set({ actions, owner: actions ? owner : null });
  },
  clear: (owner) => {
    const cur = get();
    if (cur.owner !== owner) return;
    set({ actions: null, owner: null });
  },
}));
