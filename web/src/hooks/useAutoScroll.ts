// 时间线吸底：内容增长时自动滚到底部，用户向上翻阅后停止跟随，滚回底部附近即恢复。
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

  useEffect(() => {
    const el = ref.current;
    if (el && pinned.current) el.scrollTop = el.scrollHeight;
  }, [dep]);

  return ref;
}
