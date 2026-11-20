// 「已进行多久」的人读计时（1s 粒度）：调用方给一个**稳定基准时刻**（会话起点 /
// 挂载时刻），返回 formatElapsed 单源的时长（47s / 2m44s / 1h03m）。
//
// ⚠️ 基准只取**首次渲染**时的值：父级每秒重渲染时传 `Date.now()` 也不会让计时归零。
// ⚠️ 之前两处各自 `Math.round(秒) + 's'`（生成槽 / 流式头）⇒ 164s 这种数字既难读、
// 两处还算得不一样；格式化收口到 utils/elapsed.formatElapsed。
import { useEffect, useRef, useState } from 'react';
import { formatElapsed } from '../../utils/elapsed';

export function useElapsedText(since: number): string {
  const base = useRef(since);
  const [, tick] = useState(0);
  useEffect(() => {
    const t = setInterval(() => tick((n) => n + 1), 1000);
    return () => clearInterval(t);
  }, []);
  return formatElapsed(Math.max(0, Date.now() - base.current));
}