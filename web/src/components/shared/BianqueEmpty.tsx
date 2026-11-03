// 空态插画：扁鹊意象——悬壶葫芦 + 切脉心电线（望闻问切给机器看病）。
// 灰调走主题 CSS 变量（明暗自适应）；心电线待机慢扫、蓝光点沿线路径游走
// （animateMotion 的 dur 须与 styles.css 里 .bq-ecg-anim 的 3.6s 保持一致）。
//
// 尺寸变体（批次四百六十九）：默认 140×104 是**空态独立页面**的尺度（欢迎台/
// 空列表），但**表格内空态**用它会让空态区高 ~180px（插画本身 104px + 上下留白）
// ⇒ 表格空态密集时像散架的卡片。⇒ 增 compact 档（96×72）供表格/抽屉内使用。
//
// ⚠️ viewBox 固定 160×118：变体只改**渲染尺寸**，不改坐标系 ⇒ 路径/动画坐标无需改。
export function BianqueEmpty(props: { size?: 'default' | 'compact' }) {
  const { size = 'default' } = props;
  const ecg = 'M60 88 H70 L76 76 L82 99 L87 88 H100';
  const w = size === 'compact' ? 96 : 140;
  const h = size === 'compact' ? 72 : 104;
  return (
    <svg width={w} height={h} viewBox="0 0 160 118" fill="none" aria-hidden className="bq-ecg-anim">
      <defs>
        <linearGradient id="bq-gourd" x1="80" y1="26" x2="80" y2="108" gradientUnits="userSpaceOnUse">
          <stop style={{ stopColor: 'var(--bq-gourd-a)' }} />
          <stop offset={1} style={{ stopColor: 'var(--bq-gourd-b)' }} />
        </linearGradient>
      </defs>
      <ellipse cx="80" cy="112" rx="34" ry="5.5" style={{ fill: 'var(--bq-shadow)' }} />
      <rect x="75.5" y="10" width="9" height="9" rx="3" style={{ fill: 'var(--bq-fitting)' }} />
      <rect x="71.5" y="19" width="17" height="7" rx="3.5" style={{ fill: 'var(--bq-fitting)' }} />
      <path
        d="M80 26 C91 26 97 33.5 96.5 42.5 C96 50.5 92 55 87.5 58 C95 62.5 105.5 68 105.5 82 C105.5 96.5 94.5 107 80 107 C65.5 107 54.5 96.5 54.5 82 C54.5 68 65 62.5 72.5 58 C68 55 64 50.5 63.5 42.5 C63 33.5 69 26 80 26 Z"
        fill="url(#bq-gourd)"
      />
      <ellipse cx="71" cy="38" rx="8.5" ry="5" transform="rotate(-28 71 38)" style={{ fill: 'var(--bq-sheen)' }} />
      <path
        className="bq-ecg-run"
        pathLength={100}
        d={ecg}
        stroke="#4096FF"
        strokeWidth="3.5"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
      <circle className="bq-ecg-head" r="2.6" fill="#4096FF">
        <animateMotion
          dur="3.6s"
          repeatCount="indefinite"
          calcMode="linear"
          keyPoints="0;1;1"
          keyTimes="0;0.45;1"
          path={ecg}
        />
      </circle>
    </svg>
  );
}
