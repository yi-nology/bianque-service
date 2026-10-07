// 新建会话弹窗的全局开关（spec 2026-09-19-console-workbench-simplify；二百一十三收敛：
// 发起类入口走 assetNav.openWelcome 空态直发，本弹窗只剩欢迎台「更多选项」高级表单、
// 工作台内置流 compose 卡与专家粘性等显式绑定入口）。
// entry 预置已随「意图驱动创建」移除——业务类型与目标不再手选，由系统识别或在
// 会话里反问（2026-09-23）。仿 automationDraftStore 先例：全局 store 而非 props 透传，
// 因 VIEW_PANES 是静态 JSX。
import { create } from 'zustand';

interface CreateSessionState {
  open: boolean;
  openWith: () => void;
  close: () => void;
}

export const useCreateSessionStore = create<CreateSessionState>((set) => ({
  open: false,
  openWith: () => set({ open: true }),
  close: () => set({ open: false }),
}));
