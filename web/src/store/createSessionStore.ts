// 新建会话弹窗的全局开关（spec 2026-09-19-console-workbench-simplify）：
// 会话列表「新建」/ 空态新建 / 总览「报障·巡检」快捷入口三处共用一个 Modal 实例；
// entry 用于总览快捷按钮预置入口（undefined = 默认报障，由 Modal 表单兜底）。
// 仿 automationDraftStore 先例：全局 store 而非 props 透传，因 VIEW_PANES 是静态 JSX。
import { create } from 'zustand';

export type SessionEntry = 'incident' | 'patrol' | 'query';

interface CreateSessionState {
  open: boolean;
  entry?: SessionEntry;
  openWith: (entry?: SessionEntry) => void;
  close: () => void;
}

export const useCreateSessionStore = create<CreateSessionState>((set) => ({
  open: false,
  entry: undefined,
  openWith: (entry) => set({ open: true, entry }),
  close: () => set({ open: false, entry: undefined }),
}));
