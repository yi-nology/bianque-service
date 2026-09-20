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
