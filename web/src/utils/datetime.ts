// 时间格式化单源（批次三十一收敛三套同义实现与无守卫内联）：空/脏时间串统一回退
// fallback，不再渲染 "Invalid Date"。输出固定 YYYY-MM-DD HH:mm——不随浏览器 locale
// 漂移（英文环境曾渲染 "9/30/2026, 2:56:55 PM"，与中文界面相悖且列宽抖动）。
export function fmtDateTime(v?: string | null, fallback = '-'): string {
  if (!v) return fallback;
  const d = new Date(v);
  if (Number.isNaN(d.getTime())) return fallback;
  const p = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

// 本地时间 → RFC3339（带时区偏移，服务端 time.Parse(RFC3339) 可解）。
// 批610 从 AutomationFormDrawer 内联提升为单源（编辑页/抽屉两处消费）。
export function toLocalRFC3339(d: Date): string {
  const pad = (n: number) => String(n).padStart(2, '0');
  const off = -d.getTimezoneOffset();
  const sign = off >= 0 ? '+' : '-';
  const abs = Math.abs(off);
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}${sign}${pad(Math.floor(abs / 60))}:${pad(abs % 60)}`;
}

// 未来相对时间（定时任务卡「下次运行」行内用）：N 分钟后/N 小时后/N 天后，≤30 天内用
// 相对，之外回退空串（调用方 fmtDateTime 兜底绝对时间）；已过期/脏时间同样返回空串
// ——不显形误导（ZCode 口径：过期一律不展示）。now 参数供测试注入。
export function fmtRelativeFuture(v?: string | null, now = Date.now(), fallback = ''): string {
  if (!v) return fallback;
  const d = new Date(v);
  if (Number.isNaN(d.getTime())) return fallback;
  const diff = d.getTime() - now;
  if (diff <= 0) return fallback;
  if (diff < 60_000) return '1 分钟内';
  if (diff < 3_600_000) return `${Math.floor(diff / 60_000)} 分钟后`;
  if (diff < 86_400_000) return `${Math.floor(diff / 3_600_000)} 小时后`;
  if (diff <= 30 * 86_400_000) return `${Math.floor(diff / 86_400_000)} 天后`;
  return fallback;
}

// 相对时间（紧凑行内用：总览最近会话行等）：刚刚/N 分前/N 小时前/N 天前，越过 7 天
// 回退 MM-DD。未来时间（时钟漂移）按刚刚处理；now 参数供测试注入。
export function fmtRelative(v?: string | null, now = Date.now(), fallback = ''): string {
  if (!v) return fallback;
  const d = new Date(v);
  if (Number.isNaN(d.getTime())) return fallback;
  const diff = now - d.getTime();
  if (diff < 60_000) return '刚刚';
  if (diff < 3_600_000) return `${Math.floor(diff / 60_000)} 分前`;
  if (diff < 86_400_000) return `${Math.floor(diff / 3_600_000)} 小时前`;
  if (diff < 7 * 86_400_000) return `${Math.floor(diff / 86_400_000)} 天前`;
  const p = (n: number) => String(n).padStart(2, '0');
  return `${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

// 时钟面（时:分:秒；时间线/思维流条目时间）。固定 24 小时制，理由同上。
export function fmtClock(v?: string | null, fallback = ''): string {
  if (!v) return fallback;
  const d = new Date(v);
  if (Number.isNaN(d.getTime())) return fallback;
  const p = (n: number) => String(n).padStart(2, '0');
  return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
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
