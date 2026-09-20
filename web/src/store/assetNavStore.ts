// 资产页跨页导航（完整版规划 Phase E 血缘「跳转对侧」）：view 全局化 + focus 高亮目标。
// view 的唯一事实源是 URL hash（#/experts 形态）：navigate 写 hash，hashchange（前进/后退/
// 手改 URL/外链）同步回 store；focus 带自增 seq 仅存内存（页内高亮是瞬态，不入 URL）。
import { create } from 'zustand';
import { useSessionStore } from './sessionStore';
import { parseViewHash } from '../routes';
import type { AssetView } from '../routes';

export type { AssetView } from '../routes';

interface AssetNavState {
  view: AssetView;
  focus: string | null; // 目标页内高亮的 slug/技能名/server 名
  focusSeq: number;
  navigate: (view: AssetView, focus?: string) => void;
  openSession: (id: string) => void;
  clearFocus: () => void;
}

export const useAssetNav = create<AssetNavState>((set, get) => ({
  view: parseViewHash(window.location.hash) ?? 'sessions',
  focus: null,
  focusSeq: 0,
  navigate: (view, focus) => {
    const target = `#/${view}`;
    if (window.location.hash !== target) window.location.hash = target;
    set((s) => ({ view, focus: focus ?? null, focusSeq: focus ? s.focusSeq + 1 : s.focusSeq }));
  },
  // openSession 跳会话时间线（批次三十一收敛三处三写）：切会话页并选中目标会话。
  // 两步同帧执行，顺序无观察面差异。
  openSession: (id) => {
    get().navigate('sessions');
    void useSessionStore.getState().selectSession(id);
  },
  clearFocus: () => set({ focus: null }),
}));

// hashchange 不触发 navigate（浏览器前进/后退、外链、手改地址）——只在不一致且可解析时
// 覆盖 view；focus/seq 归 navigate 专管，避免回写互相踩。旧深链（#approval= 等）解析为
// null，不在此处理。
if (typeof window !== 'undefined') {
  window.addEventListener('hashchange', () => {
    const v = parseViewHash(window.location.hash);
    if (v && v !== useAssetNav.getState().view) useAssetNav.setState({ view: v });
  });
}
