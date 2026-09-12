// 输入条草稿（跨组件注入）：时间线卡片的快捷应答（澄清选项）把回答文本送进底部输入条。
// 只做「预填」不做自动发送——确认权在用户，与 automationDraftStore 同一心智。
import { create } from 'zustand';

interface ComposerDraftState {
  draft: string;
  seq: number; // 递增序号：同文本连续两次点击也能触发 Composer 侧 effect
  setDraft: (text: string) => void;
  consume: () => void;
}

export const useComposerDraftStore = create<ComposerDraftState>((set) => ({
  draft: '',
  seq: 0,
  setDraft: (text) => set((s) => ({ draft: text, seq: s.seq + 1 })),
  consume: () => set({ draft: '' }),
}));
