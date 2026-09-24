// 时间格式化单源（批次三十一收敛三套同义实现与无守卫内联）：空/脏时间串统一回退
// fallback，不再渲染 "Invalid Date"。
export function fmtDateTime(v?: string | null, fallback = '-'): string {
  if (!v) return fallback;
  const d = new Date(v);
  return Number.isNaN(d.getTime()) ? fallback : d.toLocaleString();
}

// 时钟面（时:分:秒；时间线/思维流条目时间）。
export function fmtClock(v?: string | null, fallback = ''): string {
  if (!v) return fallback;
  const d = new Date(v);
  return Number.isNaN(d.getTime()) ? fallback : d.toLocaleTimeString();
}

// 秒段格式化：≥60s → "XmYs"，否则 "X.Xs"（环节卡/步骤树/专家组三处共用，曾三份复制）。
function fmtSeconds(sec: number): string {
  return sec >= 60 ? `${Math.floor(sec / 60)}m${Math.round(sec % 60)}s` : `${sec.toFixed(1)}s`;
}

// 环节耗时（起止 ISO 串；缺起止/脏时间/倒挂 → null 不显示）。
export function durationText(startedAt?: string | null, finishedAt?: string | null): string | null {
  if (!startedAt || !finishedAt) return null;
  const start = new Date(startedAt).getTime();
  const end = new Date(finishedAt).getTime();
  if (Number.isNaN(start) || Number.isNaN(end) || end < start) return null;
  return fmtSeconds((end - start) / 1000);
}

// 组级耗时（成员起止的包络：并行组真实墙钟时间）。steps 为环节 VM 结构（step 字段）。
export function envelopeDurationText(
  steps: { step: { started_at?: string | null; finished_at?: string | null } }[],
): string | null {
  let minStart = Infinity;
  let maxEnd = -Infinity;
  for (const s of steps) {
    const st = s.step.started_at ? new Date(s.step.started_at).getTime() : NaN;
    const en = s.step.finished_at ? new Date(s.step.finished_at).getTime() : NaN;
    if (!Number.isNaN(st)) minStart = Math.min(minStart, st);
    if (!Number.isNaN(en)) maxEnd = Math.max(maxEnd, en);
  }
  if (!Number.isFinite(minStart) || !Number.isFinite(maxEnd) || maxEnd < minStart) return null;
  return fmtSeconds((maxEnd - minStart) / 1000);
}
