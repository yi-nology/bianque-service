// usePolling 定时轮询骨架单源（批次三十一收敛三套手写）：mount 立即一拍 + 每 ms 一拍；
// whenHidden=false 时页面不可见跳过该拍（节流而非积压）。fn 经 ref 恒取最新闭包；
// deps 变化重启轮询（ApprovalsView 按 tab 重启语义）。返回手动触发器。
import { useEffect, useRef } from 'react';

export function usePolling(
  fn: () => void,
  ms: number,
  opts: { whenHidden?: boolean; deps?: unknown[] } = {},
): { trigger: () => void } {
  const { whenHidden = true, deps = [] } = opts;
  const latest = useRef(fn);
  latest.current = fn;
  useEffect(() => {
    const tick = () => {
      if (!whenHidden && document.hidden) return;
      latest.current();
    };
    tick();
    const timer = setInterval(tick, ms);
    return () => clearInterval(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- 重启依赖由调用方显式传入 deps
  }, [ms, whenHidden, ...deps]);
  return { trigger: () => latest.current() };
}
