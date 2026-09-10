// 打字机逐字揭示：rAF 时间驱动（掉帧/切页签回来自动补齐，不与真实时长脱钩）。
// enabled=false（历史回放/减少动效）直接整段呈现；full 增长（流式分片追加）从已揭示处续打。
import { useEffect, useRef, useState } from 'react';
import { advance, typingCps } from '../utils/typewriter';

export interface TypewriterState {
  text: string; // 已揭示前缀（含打字中）
  typing: boolean; // 揭示进行中（光标显示的依据）
}

// 已揭示完毕的段落缓存：视图切换（流式↔树形）会重挂组件，打完的内容不重播动画。
// 封顶防长会话膨胀（重开旧会话重播一次无伤大雅，反而有"回应感"）。
const REVEALED_CAP = 32;
const revealed = new Set<string>();

function prefersReducedMotion(): boolean {
  return typeof window !== 'undefined' && window.matchMedia?.('(prefers-reduced-motion: reduce)').matches === true;
}

function markRevealed(text: string): void {
  revealed.delete(text); // 重插入维持插入序，淘汰最老的
  revealed.add(text);
  if (revealed.size > REVEALED_CAP) {
    revealed.delete(revealed.values().next().value as string);
  }
}

export function useTypewriter(full: string, enabled: boolean): TypewriterState {
  const [count, setCount] = useState(() => (enabled && !revealed.has(full) ? 0 : full.length));
  const progressF = useRef(0); // 小数进度：低帧率下不成整字跳变
  const prevFull = useRef('');
  const rafRef = useRef(0);

  useEffect(() => {
    const active = enabled && !revealed.has(full) && !prefersReducedMotion();
    // 流式增长（新 full 是已见前缀的延长）续打；换段/回退则从头揭
    if (!full.startsWith(prevFull.current)) progressF.current = 0;
    prevFull.current = full;

    if (!active || progressF.current >= full.length) {
      cancelAnimationFrame(rafRef.current);
      progressF.current = full.length;
      setCount(full.length);
      if (active) markRevealed(full);
      return;
    }

    let last = performance.now();
    const cps = typingCps(full.length);
    const tick = (ts: number) => {
      progressF.current = advance(progressF.current, cps, ts - last, full.length);
      last = ts;
      setCount(Math.floor(progressF.current));
      if (progressF.current < full.length) {
        rafRef.current = requestAnimationFrame(tick);
      } else {
        markRevealed(full);
      }
    };
    rafRef.current = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(rafRef.current);
  }, [full, enabled]);

  return { text: full.slice(0, count), typing: count < full.length };
}
