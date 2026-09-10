// 时间线吸底：内容增长时自动滚到底部，用户向上翻阅后停止跟随，滚回底部附近即恢复。
// 两路触发：dep 变化（新节点/新事件）+ DOM 子树增长（打字机逐字揭示不产生新 item，
// 只改文本节点——MutationObserver 兜住这类"内容长高"，rAF 合并同帧多次变更）。
import { useEffect, useRef } from 'react';
import type { RefObject } from 'react';

const PIN_THRESHOLD_PX = 48;

export function useAutoScroll<T extends HTMLElement>(dep: unknown): RefObject<T> {
  const ref = useRef<T | null>(null);
  const pinned = useRef(true);

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const onScroll = () => {
      pinned.current = el.scrollHeight - el.scrollTop - el.clientHeight < PIN_THRESHOLD_PX;
    };
    el.addEventListener('scroll', onScroll, { passive: true });
    return () => el.removeEventListener('scroll', onScroll);
  }, []);

  const stick = () => {
    const el = ref.current;
    if (el && pinned.current) el.scrollTop = el.scrollHeight;
  };

  useEffect(() => {
    stick();
  }, [dep]);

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
  }, []);

  return ref;
}
