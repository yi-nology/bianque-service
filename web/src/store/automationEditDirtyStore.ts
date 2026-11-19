// 定时任务编辑态脏标记（批616）：AutomationEditView 把 isDirty 同步进来，
// WorkflowsView 的 Tab 切换器读它做「放弃未保存的修改？」确认——堵住「切 Tab 卸载
// 编辑树 ⇒ 脏数据静默丢失」（侦察痛点 #1）。tiny store，无业务取数。
import { create } from 'zustand';

interface EditDirtyState {
  dirty: boolean;
  setDirty: (d: boolean) => void;
}

export const useAutomationEditDirty = create<EditDirtyState>(set => ({
  dirty: false,
  setDirty: d => set({ dirty: d }),
}));
