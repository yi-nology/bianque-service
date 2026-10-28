// 停靠面板拖拽把手（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §4.1）。
//
// ⭐ 拖拽纪律（octop 对标实弹）：**拖拽期直接改 DOM 的 style，pointerup 才进
// React state**。否则每次 pointermove 都触发整棵会话树重渲染——会话树里有
// markdown 预览、iframe、图表，代价是数量级的差异（octop 用同一手法，
// 见 ChatDockPanels 的 usePanelResize）。
//
// ⭐ 跨组件信号：拖拽期间给面板打 `data-dock-resizing="1"`——markdown 预览据此
// 冻结已渲染 DOM 快照、Monaco 据此暂停 automaticLayout，否则拖拽时预览不断回流抖动。
import { useCallback, useRef, useState } from 'react';
import { clampDockSize } from '../../store/workbenchStore';
import type { WorkbenchDockMode } from './types';

export interface DockResizeHandlers {
  onPointerDown: (e: React.PointerEvent<HTMLDivElement>) => void;
  isResizing: boolean;
}

/**
 * 停靠面板拖拽。
 *
 * @param mode 决定拖拽轴（right=水平、bottom=垂直）。
 * @param onCommit 拖拽结束时提交最终尺寸（写 store + 落盘）。
 */
export function useDockResize(
  mode: WorkbenchDockMode,
  onCommit: (n: number) => void,
): DockResizeHandlers {
  const [isResizing, setIsResizing] = useState(false);
  const startRef = useRef<{ pos: number; size: number } | null>(null);
  const panelRef = useRef<HTMLElement | null>(null);
  const modeRef = useRef(mode);
  modeRef.current = mode;

  const onPointerDown = useCallback(
    (e: React.PointerEvent<HTMLDivElement>) => {
      if (e.button !== 0) return;
      e.preventDefault();
      e.stopPropagation();

      // 把手是面板的**前一个兄弟节点**（DOM 约定），据此拿到被拖的面板。
      const handle = e.currentTarget;
      const sibling = handle.nextElementSibling;
      const panel = sibling instanceof HTMLElement ? sibling : null;
      panelRef.current = panel;
      if (panel) {
        panel.setAttribute('data-dock-resizing', '1');
        panel.setAttribute('data-dock-panel', '');
      }

      const pos = modeRef.current === 'right' ? e.clientX : e.clientY;
      const rect = panel?.getBoundingClientRect();
      const current =
        rect && modeRef.current === 'right' ? rect.width : rect ? rect.height : 0;
      startRef.current = { pos, size: current || 0 };
      setIsResizing(true);

      const onMove = (ev: PointerEvent) => {
        const st = startRef.current;
        const el = panelRef.current;
        if (!st || !el) return;
        const now = modeRef.current === 'right' ? ev.clientX : ev.clientY;
        // right：把手在面板**左边**，向左拖 = 变宽 ⇒ 增量 = 起点 - 当前。
        // bottom：把手在面板**上边**，向下拖 = 变矮 ⇒ 增量 = 起点 - 当前。
        // （两模式同号，方向语义由把手位置决定，不是两套算法。）
        const next = clampDockSize(st.size + (st.pos - now), modeRef.current);
        // ⭐ 拖拽期只改 DOM，不进 state。
        if (modeRef.current === 'right') el.style.width = `${next}px`;
        else el.style.height = `${next}px`;
      };

      const onUp = () => {
        window.removeEventListener('pointermove', onMove);
        window.removeEventListener('pointerup', onUp);
        const el = panelRef.current;
        if (el) {
          el.removeAttribute('data-dock-resizing');
          const rect = el.getBoundingClientRect();
          onCommit(modeRef.current === 'right' ? rect.width : rect.height);
        }
        panelRef.current = null;
        startRef.current = null;
        setIsResizing(false);
      };

      window.addEventListener('pointermove', onMove);
      window.addEventListener('pointerup', onUp);
    },
    [onCommit],
  );

  return { onPointerDown, isResizing };
}
