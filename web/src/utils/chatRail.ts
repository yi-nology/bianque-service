// 会话历史栏（octop chat history rail）开合初值的解析：纯函数，唯一事实源。
//
// 对标 octop `useChatSidebarState.ts` 的 resolveChatSidebarDefaultOpen：
//   · 显式偏好（localStorage）优先——用户点过 ⇄ 就听用户的；
//   · 无偏好时：视口宽度 ≥ 断点才默认展开。
//
// # 为什么必须有这个断点（实弹，非推演）
//
// 侧栏(220) + 历史栏(280) = 500px 固定占位。1024px 视口下主区只剩 524px，
// 会话头动作区（队列/自动/设目标/分享/提炼/大脑）整排溢出到视口右侧 ⇒
// 「大脑」按钮既看不见也点不到（2026-10-22 实弹：按钮 right=1269 > 视口 1024）。
//
// 断点推导：主区保底宽 640（SideNav 的 MAIN_MIN_WIDTH）+ 侧栏 220 + 历史栏 280
// = 1140 ⇒ 取 1200（= octop 的 CHAT_SIDEBAR_WIDE_BREAKPOINT，对标优先）：
// 1200px 时主区实得 700px ≥ 640 保底。
//
// # 为什么不是「窄屏把列表搬回导航栏」
//
// octop 对同一问题的解法是**窄视口默认收起**（列表仍是独立栏，⇄ 随时可开），
// 不是把列表塞回导航栏——搬回去会同时破两件事：
//   ① 侧栏「纯导航」的一致性（台账 §8.57 刚统一过，两个页面结构必须一致）；
//   ② 收起态的可达性（列表跟着侧栏一起折叠 ⇒ 用户被卡在看不见会话的状态）。
// 故此处取 octop 同款：默认收起 + 开关常在。

/** 视口宽度 ≥ 此值时，会话历史栏默认展开（octop CHAT_SIDEBAR_WIDE_BREAKPOINT 同值）。 */
export const CHAT_RAIL_WIDE_BREAKPOINT = 1200;

/**
 * 解析历史栏的初始开合态。
 *
 * @param stored localStorage 里的历史偏好（'1' 开 / '0' 关 / null 无偏好）
 * @param viewportWidth 当前视口宽度（px）
 */
export function resolveChatRailDefaultOpen(stored: string | null, viewportWidth: number): boolean {
  if (stored === '1') return true;
  if (stored === '0') return false;
  return viewportWidth >= CHAT_RAIL_WIDE_BREAKPOINT;
}
