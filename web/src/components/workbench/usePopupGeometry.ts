// 浮窗几何（批次四百六十一）：位置/尺寸 + 拖动 + 右下角缩放。
//
// ⭐ 拖拽纪律与 `useDockResize` 同款：**拖拽期直接改 DOM 的 style，pointerup 才
// 进 React state**。否则每次 pointermove 都重渲染整棵会话树（会话树里有 markdown
// 预览 / iframe / 图表，代价是数量级的差异）。
//
// ⭐ 跨组件信号：拖拽/缩放期间给卡片打 `data-dock-resizing="1"`——markdown 预览
// 据此冻结已渲染 DOM 快照、Monaco 据此暂停 automaticLayout，否则拖动时预览不断回流抖动。
//
// 对标 octop 的 `ChatDockPanelShell` popup 模式（fixed 卡片 + 遮罩 + 右下角把手）。
// 差异：octop 另有「全屏」子态（Esc 退出），本仓**不做**——底部停靠已经覆盖
// 「要看大」的诉求，再加一个半吊子全屏只会多一个记不住的快捷键。
import { useCallback, useEffect, useRef, useState } from 'react';
import { lsGetString, lsSetString } from '../../utils/localStorage';

const KEY_POPUP = 'bianque:workbench:popup';

/** 浮窗缺省尺寸（px）。 */
export const POPUP_DEFAULT_W = 640;
export const POPUP_DEFAULT_H = 420;
/** 浮窗最小尺寸（px）——低于此内容不可读。 */
export const POPUP_MIN_W = 360;
export const POPUP_MIN_H = 240;

export interface PopupGeometry {
  x: number;
  y: number;
  w: number;
  h: number;
}

function clamp(n: number, lo: number, hi: number): number {
  return Math.min(Math.max(n, lo), hi);
}

function defaultGeometry(): PopupGeometry {
  const vw = typeof window === 'undefined' ? 1280 : window.innerWidth;
  const vh = typeof window === 'undefined' ? 800 : window.innerHeight;
  const w = Math.min(POPUP_DEFAULT_W, Math.max(POPUP_MIN_W, vw - 80));
  const h = Math.min(POPUP_DEFAULT_H, Math.max(POPUP_MIN_H, vh - 120));
  return { x: Math.max(16, Math.round((vw - w) / 2)), y: Math.max(16, Math.round((vh - h) / 2)), w, h };
}

/** 从持久化读回浮窗几何（坏值回落缺省；不越界——视口可能变小了）。 */
export function readPopupGeometry(): PopupGeometry {
  const d = defaultGeometry();
  try {
    const raw = lsGetString(KEY_POPUP);
    if (!raw) return d;
    const p = JSON.parse(raw) as Partial<PopupGeometry>;
    const vw = typeof window === 'undefined' ? 1280 : window.innerWidth;
    const vh = typeof window === 'undefined' ? 800 : window.innerHeight;
    const w = clamp(Number(p.w) || d.w, POPUP_MIN_W, Math.max(POPUP_MIN_W, vw - 32));
    const h = clamp(Number(p.h) || d.h, POPUP_MIN_H, Math.max(POPUP_MIN_H, vh - 32));
    const x = clamp(Number(p.x) || 0, 0, Math.max(0, vw - w));
    const y = clamp(Number(p.y) || 0, 0, Math.max(0, vh - h));
    return { x, y, w, h };
  } catch {
    return d;
  }
}

export interface PopupGeometryHandlers {
  /** 浮窗卡片元素（拖拽/缩放期直接改它的 style）。 */
  panelRef: React.RefObject<HTMLDivElement>;
  geom: PopupGeometry;
  /** 在标题栏按下 ⇒ 拖动。 */
  onDragStart: (e: React.PointerEvent<HTMLElement>) => void;
  /** 在右下角把手上按下 ⇒ 缩放。 */
  onResizeStart: (e: React.PointerEvent<HTMLElement>) => void;
}

export function usePopupGeometry(): PopupGeometryHandlers {
  const [geom, setGeom] = useState<PopupGeometry>(readPopupGeometry);
  const panelRef = useRef<HTMLDivElement>(null);
  const dragRef = useRef<{ startX: number; startY: number; origX: number; origY: number } | null>(null);
  const resizeRef = useRef<{ startX: number; startY: number; origW: number; origH: number } | null>(null);

  const persist = useCallback((g: PopupGeometry) => {
    lsSetString(KEY_POPUP, JSON.stringify(g));
    setGeom(g);
  }, []);

  const onDragStart = useCallback(
    (e: React.PointerEvent<HTMLElement>) => {
      if (e.button !== 0) return;
      // ⭐ 标题栏上还有 tab 按钮 / 位置菜单 / 关闭按钮 ⇒ 按在按钮上**不启动拖动**
      // （否则点一下「关闭」会先把窗口拖走）。
      if ((e.target as HTMLElement)?.closest?.('button')) return;
      e.preventDefault();
      const panel = panelRef.current;
      if (!panel) return;
      const g = readPopupGeometry();
      dragRef.current = { startX: e.clientX, startY: e.clientY, origX: g.x, origY: g.y };
      panel.setAttribute('data-dock-resizing', '1');
      // 拖拽期禁选：否则「拖着面板」会顺带选中面板里的文字。
      panel.style.userSelect = 'none';

      const onMove = (ev: PointerEvent) => {
        const st = dragRef.current;
        if (!st) return;
        const vw = window.innerWidth;
        const vh = window.innerHeight;
        const w = panel.offsetWidth;
        const h = panel.offsetHeight;
        const x = clamp(st.origX + (ev.clientX - st.startX), 0, Math.max(0, vw - w));
        const y = clamp(st.origY + (ev.clientY - st.startY), 0, Math.max(0, vh - h));
        panel.style.left = `${x}px`;
        panel.style.top = `${y}px`;
      };
      const onUp = () => {
        window.removeEventListener('pointermove', onMove);
        window.removeEventListener('pointerup', onUp);
        const st = dragRef.current;
        dragRef.current = null;
        if (!panel) return;
        panel.removeAttribute('data-dock-resizing');
        panel.style.userSelect = '';
        if (!st) return;
        persist({
          x: parseInt(panel.style.left, 10) || 0,
          y: parseInt(panel.style.top, 10) || 0,
          w: panel.offsetWidth,
          h: panel.offsetHeight,
        });
      };
      window.addEventListener('pointermove', onMove);
      window.addEventListener('pointerup', onUp);
    },
    [persist],
  );

  const onResizeStart = useCallback(
    (e: React.PointerEvent<HTMLElement>) => {
      if (e.button !== 0) return;
      e.preventDefault();
      e.stopPropagation();
      const panel = panelRef.current;
      if (!panel) return;
      const g = readPopupGeometry();
      resizeRef.current = { startX: e.clientX, startY: e.clientY, origW: g.w, origH: g.h };
      panel.setAttribute('data-dock-resizing', '1');
      panel.style.userSelect = 'none';

      const onMove = (ev: PointerEvent) => {
        const st = resizeRef.current;
        if (!st) return;
        const vw = window.innerWidth;
        const vh = window.innerHeight;
        const w = clamp(st.origW + (ev.clientX - st.startX), POPUP_MIN_W, vw - 32);
        const h = clamp(st.origH + (ev.clientY - st.startY), POPUP_MIN_H, vh - 32);
        panel.style.width = `${w}px`;
        panel.style.height = `${h}px`;
      };
      const onUp = () => {
        window.removeEventListener('pointermove', onMove);
        window.removeEventListener('pointerup', onUp);
        const st = resizeRef.current;
        resizeRef.current = null;
        if (!panel) return;
        panel.removeAttribute('data-dock-resizing');
        panel.style.userSelect = '';
        if (!st) return;
        persist({
          x: parseInt(panel.style.left, 10) || 0,
          y: parseInt(panel.style.top, 10) || 0,
          w: panel.offsetWidth,
          h: panel.offsetHeight,
        });
      };
      window.addEventListener('pointermove', onMove);
      window.addEventListener('pointerup', onUp);
    },
    [persist],
  );

  // 视口变小 ⇒ 浮窗可能越界 ⇒ 拉回来（否则卡片一半在屏外、抓手点不到）。
  useEffect(() => {
    const onResize = () => {
      setGeom((prev) => {
        const vw = window.innerWidth;
        const vh = window.innerHeight;
        const w = Math.min(prev.w, Math.max(POPUP_MIN_W, vw - 32));
        const h = Math.min(prev.h, Math.max(POPUP_MIN_H, vh - 32));
        const x = clamp(prev.x, 0, Math.max(0, vw - w));
        const y = clamp(prev.y, 0, Math.max(0, vh - h));
        if (x === prev.x && y === prev.y && w === prev.w && h === prev.h) return prev;
        return { x, y, w, h };
      });
    };
    window.addEventListener('resize', onResize);
    return () => window.removeEventListener('resize', onResize);
  }, []);

  return { panelRef, geom, onDragStart, onResizeStart };
}
