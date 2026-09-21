// cron 人话摘要（批次三十七，对标 ZCode automationFormat.describeCron）：五段 cron 的
// 常见形态翻成人话，翻不动的（范围/列表/复合步进）返回 null——调用方回落原始表达式
// 标「自定义」。服务器本地时区语义与人话一致，不做时区换算。

const WEEK = ['日', '一', '二', '三', '四', '五', '六'];

function hhmm(h: string, m: string): string {
  return `${h.padStart(2, '0')}:${m.padStart(2, '0')}`;
}

// 单字段解析：* | 数字 | */N；其余（范围/列表/复合）→ null。
function parseField(f: string): { star: boolean; step?: number; at?: number } | null {
  if (f === '*') return { star: true };
  const step = f.match(/^\*\/(\d+)$/);
  if (step) {
    const n = Number(step[1]);
    return n > 0 ? { star: true, step: n } : null;
  }
  if (/^\d+$/.test(f)) return { star: false, at: Number(f) };
  return null;
}

// describeCron 五段 cron → 人话；不认识的形态返回 null（调用方标「自定义」）。
export function describeCron(expr: string): string | null {
  const parts = expr.trim().split(/\s+/);
  if (parts.length !== 5) return null;
  const [minF, hourF, domF, monF, dowF] = parts;
  const min = parseField(minF);
  const hour = parseField(hourF);
  const dom = parseField(domF);
  const mon = parseField(monF);
  const dow = parseField(dowF);
  if (!min || !hour || !dom || !mon || !dow) return null;
  // 月与日/周必须落在「*」或纯数字上，步进形态不翻（罕见且易翻错）
  if (mon.step || dom.step || dow.step) return null;

  // 每 N 分钟
  if (min.step && hour.star && !hour.step && dom.star && dow.star) return `每 ${min.step} 分钟`;
  // 每小时（第 M 分）——hour 步进形态（*/N）归「每 N 小时」，须先排除
  if (hour.star && !hour.step && typeof min.at === 'number' && dom.star && dow.star) {
    return min.at === 0 ? '每小时整点' : `每小时第 ${min.at} 分`;
  }
  // 分钟必须是指定值才可翻成「某时刻」形态
  if (typeof min.at !== 'number') return null;
  const t = hhmm(hourF, minF);
  // 每天或每 N 小时的固定时刻
  if (dom.star && dow.star) {
    if (typeof hour.at === 'number') return `每天 ${t}`;
    if (hour.step) return `每 ${hour.step} 小时的第 ${minF} 分`;
  }
  // 每周 X（dow 0-6，0/7=日）
  if (typeof dow.at === 'number' && dom.star && typeof hour.at === 'number') {
    const w = WEEK[dow.at % 7];
    return w ? `每周${w} ${t}` : null;
  }
  // 每月 D 日
  if (typeof dom.at === 'number' && dow.star && typeof hour.at === 'number') {
    return `每月 ${dom.at} 日 ${t}`;
  }
  return null;
}
