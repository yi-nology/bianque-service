// 资产页焦点消费（血缘「跳转对侧」）：目标页取 focus 名 → 轮询等目标行/卡片渲染 →
// 滚动 + 高亮 + 清除导航焦点。命中元素约定：antd Table 行自带 data-row-key；卡片用 data-asset-name。
// 轮询是有界的（100ms × 30 ≈ 3s）：冷跳转时目标页数据仍在异步加载，单次定时查询会与
// 渲染竞速导致滚动静默丢失（审查 P1）；超时未命中也放弃并清除，不留僵尸焦点。
import { useEffect, useState } from 'react';
import { useAssetNav } from '../store/assetNavStore';

const POLL_INTERVAL_MS = 100;
const POLL_MAX_TRIES = 30;

export function useAssetFocus(): string | null {
  const focus = useAssetNav((s) => s.focus);
  const focusSeq = useAssetNav((s) => s.focusSeq);
  const clearFocus = useAssetNav((s) => s.clearFocus);
  const [hit, setHit] = useState<string | null>(null);
  useEffect(() => {
    if (!focus) return;
    setHit(focus);
    let tries = 0;
    const timer = setInterval(() => {
      tries += 1;
      const el =
        document.querySelector<HTMLElement>(`[data-row-key="${CSS.escape(focus)}"]`) ??
        document.querySelector<HTMLElement>(`[data-asset-name="${CSS.escape(focus)}"]`);
      if (el) {
        el.scrollIntoView({ block: 'center', behavior: 'smooth' });
        clearInterval(timer);
        clearFocus();
      } else if (tries >= POLL_MAX_TRIES) {
        clearInterval(timer);
        clearFocus();
      }
    }, POLL_INTERVAL_MS);
    return () => clearInterval(timer);
  }, [focus, focusSeq, clearFocus]);
  return hit;
}
