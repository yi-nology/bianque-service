// 移动端视口判定（批次四百六十，从 WorkbenchDock 抽出成共享 hook）。
//
// 为什么抽出来：轨迹抽屉也要用「≤767px 走全屏」的判据，而抽屉与停靠面板
// 是两处不相邻的组件 ⇒ 判据必须**单源**，否则两处的断点各自漂移
// （「一个 767 一个 768」这类不一致在窄屏上表现为「面板全屏了抽屉没全屏」）。
//
// ⚠️ 断点值与 `store/workbenchStore.ts` 的 MOBILE_BREAKPOINT、
// `styles.css` 的 `@media (max-width: 767px)` 三处同口径——改一处要改三处。
import { useEffect, useState } from 'react';
import { MOBILE_BREAKPOINT } from '../../store/workbenchStore';

/** 视口宽度判定（移动端强制 bottom / 抽屉全屏）。 */
export function useIsMobileViewport(): boolean {
  const [mobile, setMobile] = useState(
    () => typeof window !== 'undefined' && window.innerWidth <= MOBILE_BREAKPOINT,
  );
  useEffect(() => {
    const onResize = () => setMobile(window.innerWidth <= MOBILE_BREAKPOINT);
    window.addEventListener('resize', onResize);
    return () => window.removeEventListener('resize', onResize);
  }, []);
  return mobile;
}
