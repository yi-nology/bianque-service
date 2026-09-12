// 定时化建议抽屉的全局驱动（FR-11）：时间线建议卡在任何会话视图里都能唤起
// 预填抽屉；抽屉本体挂 App 根部，AutomationSuggestCard 只负责 show(draft)。
import { create } from 'zustand';
import type { AutomationSuggestDraft } from '../types/domain';

interface AutomationDraftState {
  open: boolean;
  draft: AutomationSuggestDraft | null;
  show: (draft: AutomationSuggestDraft) => void;
  close: () => void;
}

export const useAutomationDraftStore = create<AutomationDraftState>((set) => ({
  open: false,
  draft: null,
  show: (draft) => set({ open: true, draft }),
  close: () => set({ open: false }),
}));
