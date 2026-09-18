// 资产页跨页导航（完整版规划 Phase E 血缘「跳转对侧」）：view 全局化 + focus 高亮目标。
// focus 带自增 seq：同目标重复跳转也能触发（消费方按 seq 变化响应）。
import { create } from 'zustand';

export type AssetView =
  | 'sessions'
  | 'experts'
  | 'skills'
  | 'mcp'
  | 'credentials'
  | 'plugins'
  | 'automation'
  | 'chains'
  | 'overview'
  | 'approvals';

interface AssetNavState {
  view: AssetView;
  focus: string | null; // 目标页内高亮的 slug/技能名/server 名
  focusSeq: number;
  navigate: (view: AssetView, focus?: string) => void;
  clearFocus: () => void;
}

export const useAssetNav = create<AssetNavState>((set) => ({
  view: 'sessions',
  focus: null,
  focusSeq: 0,
  navigate: (view, focus) =>
    set((s) => ({ view, focus: focus ?? null, focusSeq: focus ? s.focusSeq + 1 : s.focusSeq })),
  clearFocus: () => set({ focus: null }),
}));
