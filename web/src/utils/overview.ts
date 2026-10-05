// 总览页展示工具（批次一百五十八，行业差距清偿）：同环比差值/时长人读/CSV 导出。
// CSV 为纯客户端产物（当前段已加载数据直出，零后端零依赖，批一百四十四打印导出同思路）。

// pctDelta 同环比百分比变化（cur vs prev）；prev 为 0/非数值时返回 null（无可比基线）。
export function pctDelta(cur: number, prev: number): number | null {
  if (!Number.isFinite(cur) || !Number.isFinite(prev) || prev === 0) return null;
  return ((cur - prev) / Math.abs(prev)) * 100;
}

// fmtDurMin 分钟人读：<90min 显示「N 分」，否则「x.x 小时」。
export function fmtDurMin(min: number): string {
  if (!Number.isFinite(min) || min <= 0) return '—';
  if (min < 90) return `${Math.round(min)} 分`;
  return `${(min / 60).toFixed(1)} 小时`;
}

// toCSV 二维表转 CSV 文本（RFC 4180 引号转义 + CRLF；调用方负责加 BOM）。
export function toCSV(headers: string[], rows: (string | number)[][]): string {
  const esc = (v: string | number): string => {
    const s = String(v ?? '');
    return /[",\r\n]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s;
  };
  return [headers, ...rows].map((r) => r.map(esc).join(',')).join('\r\n');
}

// downloadCSV 触发浏览器下载（BOM 前缀保 Excel 打开中文不乱码）。
export function downloadCSV(filename: string, csv: string): void {
  const blob = new Blob([`\uFEFF${csv}`], { type: 'text/csv;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  a.click();
  URL.revokeObjectURL(url);
}
