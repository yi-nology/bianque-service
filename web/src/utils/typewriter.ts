// 打字机揭示的速度/步进纯函数：后端 SSE 按整段消息下发（eino 非流式），逐字揭示在前端补。
// 速度自适应：短答复保持"人打"节奏的下限，超长报告在有限时长内收尾（不拖住看报告的人）。

// 速度下限：25 字/秒（短答复也有可感知的打字感）
export const MIN_CPS = 25;
// 速度上限：1000 字/秒（4000 字报告约 4s 打完，再长也不拖过 4s 量级）
export const MAX_CPS = 1000;
// 目标时长：典型篇幅按该时长匀速打完（速度 = 篇幅 / 目标时长，被上下限夹住）
export const TARGET_SECONDS = 2.4;

export function typingCps(len: number): number {
  const n = Math.max(0, len);
  return Math.min(MAX_CPS, Math.max(MIN_CPS, n / TARGET_SECONDS));
}

// 单帧推进：小数进度（低帧率下不成整字跳变）+ 时长钳制（标签页切回不瞬移、不吃负数）
export function advance(progress: number, cps: number, elapsedMs: number, limit: number): number {
  if (limit <= 0) return 0;
  const dt = Math.min(Math.max(elapsedMs, 0), 120);
  return Math.min(limit, progress + (cps * dt) / 1000);
}
