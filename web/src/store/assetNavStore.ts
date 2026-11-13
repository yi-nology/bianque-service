// 资产页跨页导航（完整版规划 Phase E 血缘「跳转对侧」）：view 全局化 + focus 高亮目标。
// view 的唯一事实源是 URL hash（#/experts 形态）：navigate 写 hash，hashchange（前进/后退/
// 手改 URL/外链）同步回 store；focus 带自增 seq 仅存内存（页内高亮是瞬态，不入 URL）。
// 批次一百二十五：设置组资产键（experts/credentials/…）不再整页渲染——navigate 与
// hashchange 都经 settingsHashOf 翻译为 #/settings?tab=<key>，外链/回链不断。
import { create } from 'zustand';
import { useSessionStore } from './sessionStore';
import { parseViewHash, settingsHashOf } from '../routes';
import type { AssetView } from '../routes';

export type { AssetView } from '../routes';

interface AssetNavState {
  view: AssetView;
  focus: string | null; // 目标页内高亮的 slug/技能名/server 名
  focusSeq: number;
  // 画像深链的 SPA 显式通道（批次二百二十一追加二）：会话页「画像」按钮经此把锚点
  // 递给 MemoryView——不走 hash 参数（assetNav 翻译/抹除与 React 挂载时序竞态，真机
  // 实测 SPA 点击路径 mount effect 消费不稳定）；URL 深链形态保留给刷新/外链（冷启动
  // mount 消费已实弹验证）。consume 即清（一次性）。
  subjectPagePending: { subject_kind: 'host' | 'cluster'; subject: string } | null;
  openSubjectPage: (kind: 'host' | 'cluster', subject: string) => void;
  consumeSubjectPage: () => void;
  navigate: (view: AssetView, focus?: string, tab?: string) => void;
  openSession: (id: string) => void;
  openWelcome: () => void;
  clearFocus: () => void;
}

// hash → store view 的统一翻译：仅资产键改写（回落设置页 tab）；其余键原样保留——
// #/settings?tab=x 的 query 是 SettingsView 的 tab 事实源，规范化抹掉它会把页面打回外观。
// 已撤并页面键（automation/chains 等）不再翻译（2026-10-07 兼容清扫撤 LEGACY_VIEW_HASH），
// 解析为 null 回落会话页。
// 批次二百二十一：翻译时透传 tab 之外的 query 参数（如 #/memory?subject=host:x →
// #/settings?tab=memory&subject=host:x）——资产页深链参数不再被翻译吞掉。
function resolveHash(hash: string): { view: AssetView; hash: string } | null {
  const v = parseViewHash(hash);
  if (!v) return null;
  const assetHash = settingsHashOf(v);
  if (assetHash) {
    const [, q = ''] = hash.split('?');
    const params = new URLSearchParams(q);
    params.delete('tab');
    const extra = params.toString();
    return { view: 'settings', hash: extra ? `${assetHash}&${extra}` : assetHash };
  }
  return { view: v, hash };
}

export const useAssetNav = create<AssetNavState>((set) => ({
  view: resolveHash(window.location.hash)?.view ?? 'sessions',
  focus: null,
  focusSeq: 0,
  subjectPagePending: null,
  openSubjectPage: (kind, subject) => set({ subjectPagePending: { subject_kind: kind, subject } }),
  consumeSubjectPage: () => set({ subjectPagePending: null }),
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
    // ⭐ 此处显式写与 sessionStore.selectSession 的单源写**同值幂等并存**（D1 后仍保留，
    //   2026-11-13 裁决）：曾按「机械等价」删过它（selectSession 紧随其后必写同值），
    //   但 assetNavStore.test 以 mock selectSession 隔离——把写 URL 钉为**本函数的显式
    //   职责**（批次二百追加二契约），删即 3 红实证破坏契约。等价性只在未 mock 的真实
    //   链路成立；测试是契约记录者 ⇒ 保留双写（幂等无害）。勿再做同款「等价清理」。
    const target = `#/sessions/${id}`;
    if (window.location.hash !== target) history.replaceState(null, '', target);
    set({ view: 'sessions', focus: null });
    void useSessionStore.getState().selectSession(id);
  },
  // openWelcome 回欢迎台空态直发（批次二百一十三，openSession 的清选对偶）：侧栏
  // 「新会话」/命令面板/总览「对话」等发起入口统一落到空态输入框（意图路由决定业务
  // 类型），不再弹「新会话」表单——弹窗只留给高级选项与专家粘性等显式绑定入口。
  // URL 侧抹掉 #/sessions/<id> 会话深链（replaceState 不触发 hashchange 无回环），
  // 否则空态下刷新又被深链拉回旧会话。
  openWelcome: () => {
    // 显式抹除同理保留（与 selectSession(null) 的 `#/sessions` 写同值幂等；契约见 openSession 注释）。
    if (window.location.hash !== '#/sessions') history.replaceState(null, '', '#/sessions');
    set({ view: 'sessions', focus: null });
    useSessionStore.getState().selectSession(null);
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
