// 内嵌工作台面板的**窄视口降级判定**（批次四百七十）。
//
// 缺陷本体：内嵌态面板通过 `display: contents` 参与父级 flex 布局
// （WorkbenchDock.tsx:176），面板 300px 会把主区从 804px 压到 468px
// ⇒ 会话内容轨只剩 332px ⇒ 报告卡内表格被迫横滚、行长过窄（实弹 1024px 视口）。
// 而面板自身宽度**完全合规**（workspace tab 的最小可用宽就是 300px）
// ⇒ 「面板最小宽」与「主区保底宽」两个约束互相打架，谁都不让步。
//
// 裁决：**主区保底宽优先**——视口容不下「侧栏 + 主区保底 + 面板最小宽」时，
// 内嵌面板降级为浮窗态（覆盖在上层，不挤占主区）。
//
// ⚠️ 与移动端强制 bottom 同款纪律：**模式切换是布局事实不是用户偏好**
// ⇒ 不写持久化（回宽视口仍按用户上次选的形态走）。
//
// 判据单源：断点/下限在 store/workbenchStore.ts（fitsInlineDock），
// 本文件只负责「取视口宽与侧栏宽 + 响应变化」。
import { useEffect, useState } from 'react';
import { fitsInlineDock, TAB_MIN_WIDTH } from '../../store/workbenchStore';
import type { WorkbenchTabKind } from './types';

/** 侧栏折叠宽（与 SideNav 的 collapsedWidth 同值）。 */
const SIDER_COLLAPSED_WIDTH = 56;
/** 侧栏展开宽（与 SideNav 的 WIDTH_DEFAULT 同值；用户可拖拽到 200~420）。 */
const SIDER_EXPANDED_WIDTH = 220;

/**
 * 读当前侧栏实际宽度（px）：折叠时 56、展开时取 DOM 实测（用户可拖拽）。
 * 读不到 DOM（非浏览器环境）时回落展开宽。
 */
function readSiderWidth(): number {
  if (typeof document === 'undefined') return SIDER_EXPANDED_WIDTH;
  const sider = document.querySelector('.console-sider');
  if (!sider) return SIDER_EXPANDED_WIDTH;
  const w = sider.getBoundingClientRect().width;
  // 折叠态的 antd Sider 会保留一个极窄的占位（56px）——按阈值判定更稳。
  if (w > 0 && w <= SIDER_COLLAPSED_WIDTH + 4) return SIDER_COLLAPSED_WIDTH;
  return Math.round(w) || SIDER_EXPANDED_WIDTH;
}

/**
 * 当前视口下是否**放得下**内嵌面板。
 *
 * @param activeTab 当前面板 tab（决定该 tab 的最小可用宽）
 */
export function useFitsInlineDock(activeTab: WorkbenchTabKind): boolean {
  const [fits, setFits] = useState(
    () =>
      typeof window !== 'undefined' &&
      fitsInlineDock(window.innerWidth, readSiderWidth(), TAB_MIN_WIDTH[activeTab] ?? 280),
  );

  useEffect(() => {
    const evaluate = () =>
      setFits(fitsInlineDock(window.innerWidth, readSiderWidth(), TAB_MIN_WIDTH[activeTab] ?? 280));
    evaluate();
    window.addEventListener('resize', evaluate);
    return () => window.removeEventListener('resize', evaluate);
  }, [activeTab]);

  return fits;
}
