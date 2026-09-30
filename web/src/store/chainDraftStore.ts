// 链草稿跨页传递（P3 专家页「生成操作流程链」，spec 2026-09-30-chain-skill-pin）：
// 专家页把预填草稿放进 store → navigate('chains') → ChainsView 挂载时 takeDraft
// 一次性取走（读后清，防陈旧草稿污染后续「新建」）。瞬态数据不入 URL（spec 结构化
// 过大）也不入 localStorage（会话级一次性语义）。
import { create } from 'zustand';
import type { ChainSpecVM } from '../utils/chainGraph';

export interface ChainDraft {
  spec: ChainSpecVM;
  sourceExpert: string; // 来源专家 slug（提示语溯源用）
}

interface ChainDraftState {
  draft: ChainDraft | null;
  setDraft: (d: ChainDraft) => void;
  takeDraft: () => ChainDraft | null;
}

export const useChainDraftStore = create<ChainDraftState>((set, get) => ({
  draft: null,
  setDraft: (d) => set({ draft: d }),
  takeDraft: () => {
    const d = get().draft;
    if (d) set({ draft: null });
    return d;
  },
}));
