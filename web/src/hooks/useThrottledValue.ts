// 高频值节流采样：值在时间窗内多次变化时只取末值（trailing 保证最终态必达）。
// 用于事件时间线：LLM 流式期 events 每帧追加，buildTimeline 全量重建 O(n²)——
// 以 100ms 节流把重建频率压到 ≤10 次/秒，语义不变（store 仍同步追加）。
import { useEffect, useRef, useState } from 'react';

export function useThrottledValue<T>(value: T, intervalMs: number): T {
  const [snapshot, setSnapshot] = useState(value);
  const lastFlush = useRef({ at: 0 });

  useEffect(() => {
    const elapsed = Date.now() - lastFlush.current.at;
    if (elapsed >= intervalMs) {
      lastFlush.current.at = Date.now();
      setSnapshot(value);
      return;
    }
    const timer = setTimeout(() => {
      lastFlush.current.at = Date.now();
      setSnapshot(value);
    }, intervalMs - elapsed);
    return () => clearTimeout(timer);
  }, [value, intervalMs]);

  return snapshot;
}
