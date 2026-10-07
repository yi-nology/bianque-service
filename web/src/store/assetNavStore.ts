// 资产页跨页导航（完整版规划 Phase E 血缘「跳转对侧」）：view 全局化 + focus 高亮目标。
// view 的唯一事实源是 URL hash（#/experts 形态）：navigate 写 hash，hashchange（前进/后退/
// 手改 URL/外链）同步回 store；focus 带自增 seq 仅存内存（页内高亮是瞬态，不入 URL）。
// 批次一百二十五：设置组资产键（experts/credentials/…）不再整页渲染——navigate 与
// hashchange 都经 settingsHashOf 翻译为 #/settings?tab=<key>，旧深链/回链不断。
import { create } from 'zustand';
import { useSessionStore } from './sessionStore';
import { LEGACY_VIEW_HASH, parseViewHash, settingsHashOf } from '../routes';
import type { AssetView } from '../routes';

export type { AssetView } from '../routes';

interface AssetNavState {
  view: AssetView;
  focus: string | null; // 目标页内高亮的 slug/技能名/server 名
  focusSeq: number;
  navigate: (view: AssetView, focus?: string, tab?: string) => void;
  openSession: (id: string) => void;
  clearFocus: () => void;
}

// hash → store view 的统一翻译：仅资产键改写（回落设置页 tab）；其余键原样保留——
// #/settings?tab=x 的 query 是 SettingsView 的 tab 事实源，规范化抹掉它会把页面打回外观。
// 已撤并的旧页面键（automation/chains，批次一百七十二）经 LEGACY_VIEW_HASH 原地翻译到
// 工作流页对应 Tab。
function resolveHash(hash: string): { view: AssetView; hash: string } | null {
  const v = parseViewHash(hash);
  if (!v) {
    const m = hash.match(/^#\/([a-z]+)(?:\?.*)?$/);
    const legacy = m ? LEGACY_VIEW_HASH[m[1]] : undefined;
    return legacy ? { view: 'workflows', hash: legacy } : null;
  }
  const assetHash = settingsHashOf(v);
  if (assetHash) return { view: 'settings', hash: assetHash };
  return { view: v, hash };
}

export const useAssetNav = create<AssetNavState>((set) => ({
  view: resolveHash(window.location.hash)?.view ?? 'sessions',
  focus: null,
  focusSeq: 0,
  navigate: (view, focus, tab) => {
    const resolved = resolveHash(tab ? `#/${view}?tab=${tab}` : `#/${view}`)!;
    if (window.location.hash !== resolved.hash) window.location.hash = resolved.hash;
    set((s) => ({ view: resolved.view, focus: focus ?? null, focusSeq: focus ? s.focusSeq + 1 : s.focusSeq }));
  },
  // openSession 跳会话时间线（批次三十一收敛三处三写）：切会话页并选中目标会话。
  // 两步同帧执行，顺序无观察面差异。会话选择进 URL（批次二百追加二）：写
  // #/sessions/<id> 路径形态（replaceState 不触发 hashchange，与 App 深链 handler
  // 无回环）——刷新/分享/收藏带会话定位，此前 URL 恒 #/sessions 刷新即丢选中。
  openSession: (id) => {
    const target = `#/sessions/${id}`;
    if (window.location.hash !== target) history.replaceState(null, '', target);
    set({ view: 'sessions', focus: null });
    void useSessionStore.getState().selectSession(id);
  },
  clearFocus: () => set({ focus: null }),
}));

// hashchange 不触发 navigate（浏览器前进/后退、外链、手改 URL）——只在不一致且可解析时
// 覆盖 view；focus/seq 归 navigate 专管，避免回写互相踩。旧深链（#approval= 等）解析为
// null，不在此处理。设置组资产键重写地址（replaceState 不触发 hashchange，无回环）。
if (typeof window !== 'undefined') {
  // 首载即翻译：整页打开 #/experts 时 view 初始化虽已归设置页，地址仍带旧键——
  // replaceState 重写后 SettingsView 的 readTab 才能读到 ?tab= 定位到对应段。
  const initial = resolveHash(window.location.hash);
  if (initial && window.location.hash !== initial.hash) {
    history.replaceState(null, '', initial.hash);
  }
  window.addEventListener('hashchange', () => {
    const resolved = resolveHash(window.location.hash);
    if (!resolved) return;
    if (window.location.hash !== resolved.hash) {
      history.replaceState(null, '', resolved.hash);
    }
    if (resolved.view !== useAssetNav.getState().view) {
      useAssetNav.setState({ view: resolved.view });
    }
  });
}
