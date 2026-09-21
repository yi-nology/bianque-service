// 时间线吸底：内容增长时自动滚到底部，用户向上翻阅后停止跟随，滚回底部附近即恢复。
// 两路触发：dep 变化（新节点/新事件）+ DOM 子树增长（打字机逐字揭示不产生新 item，
// 只改文本节点——MutationObserver 兜住这类"内容长高"，rAF 合并同帧多次变更）。
// 批次三十七（对标 ZCode timelineScrollAnchor）：跟随权提升为可渲染状态——解除跟随时
// UI 可浮出「回到底部」按钮（state 仅在越阈翻转时变更，滚动高频事件不触发重渲染）；
// stickToBottom 供按钮主动恢复跟随。
import { useCallback, useEffect, useRef, useState } from 'react';
import type { RefObject } from 'react';

const PIN_THRESHOLD_PX = 48;

export function useAutoScroll<T extends HTMLElement>(dep: unknown): {
  ref: RefObject<T>;
  pinned: boolean;
  stickToBottom: () => void;
} {
  const ref = useRef<T | null>(null);
  const pinnedRef = useRef(true);
  const [pinned, setPinned] = useState(true);

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const onScroll = () => {
      const now = el.scrollHeight - el.scrollTop - el.clientHeight < PIN_THRESHOLD_PX;
      if (now !== pinnedRef.current) {
        pinnedRef.current = now;
        setPinned(now);
      }
    };
    el.addEventListener('scroll', onScroll, { passive: true });
    return () => el.removeEventListener('scroll', onScroll);
  }, []);

  const stick = useCallback(() => {
    const el = ref.current;
    if (el && pinnedRef.current) el.scrollTop = el.scrollHeight;
  }, []);

  // 回到底部：显式恢复跟随权（用户点按钮），与自然滚回底部等价。
  const stickToBottom = useCallback(() => {
    pinnedRef.current = true;
    setPinned(true);
    const el = ref.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, []);

  useEffect(() => {
    stick();
  }, [dep, stick]);

  useEffect(() => {
    const el = ref.current;
    if (!el || typeof MutationObserver === 'undefined') return;
    let raf = 0;
    const mo = new MutationObserver(() => {
      if (raf) return;
      raf = requestAnimationFrame(() => {
        raf = 0;
        stick();
      });
    });
    mo.observe(el, { childList: true, subtree: true, characterData: true });
    return () => {
      mo.disconnect();
      if (raf) cancelAnimationFrame(raf);
    };
  }, [stick]);

  return { ref, pinned, stickToBottom };
}
