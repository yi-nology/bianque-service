// 定时化建议/触发器草稿的全局载体（FR-11，批616 改形）：时间线建议卡在任何会话视图里
// show(draft) + 深链进定时任务新建页；AutomationEditView 新建态 mount 消费预填后 clear()
// （读后即清，防残留污染后续手动新建）。旧 open/close Drawer 驱动面随 AutomationFormDrawer
// 一并退役——草稿不再有第二套表单。
import { create } from 'zustand';
import type { AutomationSuggestDraft } from '../types/domain';

interface AutomationDraftState {
  draft: AutomationSuggestDraft | null;
  show: (draft: AutomationSuggestDraft) => void;
  clear: () => void;
}

export const useAutomationDraftStore = create<AutomationDraftState>(set => ({
  draft: null,
  show: draft => set({ draft }),
  clear: () => set({ draft: null }),
}));
