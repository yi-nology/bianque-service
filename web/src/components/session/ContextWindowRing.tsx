// 上下文窗口环形指示器（octop ContextWindowRing 形态）：输入条右端一枚 32px 环形
// 进度，中心写占用百分比；点击弹 280px 用量明细面板（与头部「上下文构成」条**同一份**
// 读数与同一块面板——ContextUsagePanel 复用）。
//
// 与头部堆叠条的关系：堆叠条答「上下文被什么吃了」（段位构成），环答「还剩多少」
// （窗口占比）⇒ 两个面各答一问，不互相替代。octop 把二者合成一处，扁鹊保留双面
// （运维台需要段位构成诊断），但**环的形态按 octop 逐项对齐**。
import { Popover } from 'antd';
import { useContextReading, ContextUsagePanel, type PressureReading } from './ContextCompositionBar';

const R = 13; // 环半径（octop ContextWindowRing.tsx:313）
const C = 2 * Math.PI * R; // 周长
const SIZE = 32; // viewBox 边长

// 窗口占比三档色：与头部压力芯片同源（pressureTone 的同一判据——不允许两处各判一次）。
function ringTone(pct: number): string {
  if (pct >= 0.85) return '#ff4d4f';
  if (pct >= 0.7) return '#faad14';
  return 'var(--fn-color-brand)';
}

export function ContextWindowRing() {
  const reading = useContextReading();
  const pressure: PressureReading | null = reading?.pressure ?? null;
  // 无压力读数（没跑过环节 / 旧会话 / 压力面关闭）⇒ 不渲染环——空环是噪声。
  if (!reading || !pressure) return null;

  const pct = Math.max(0, Math.min(1, pressure.pct));
  const label = `${Math.round(pct * 100)}`;
  const dashOffset = C * (1 - pct);

  return (
    <Popover
      content={<ContextUsagePanel segs={reading.segs} pressure={pressure} />}
      trigger="click"
      placement="topRight"
    >
      <button
        type="button"
        className="context-ring"
        role="progressbar"
        aria-valuenow={Number(label)}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-label={`上下文窗口占用 ${label}%`}
        title={`上下文窗口占用 ${label}%（点击看构成）`}
      >
        <svg className="context-ring-svg" viewBox={`0 0 ${SIZE} ${SIZE}`} aria-hidden>
          <circle className="context-ring-track" cx="16" cy="16" r={R} fill="none" strokeWidth="3" />
          <circle
            className="context-ring-progress"
            cx="16"
            cy="16"
            r={R}
            fill="none"
            strokeWidth="3"
            stroke={ringTone(pct)}
            strokeDasharray={C}
            strokeDashoffset={dashOffset}
            strokeLinecap="round"
            transform="rotate(-90 16 16)"
          />
        </svg>
        <span className="context-ring-label">{label}</span>
      </button>
    </Popover>
  );
}
