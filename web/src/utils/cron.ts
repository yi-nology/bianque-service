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

// dowRangeLabel 星期字段的范围/列表人话化（批618）：工作日/周末/指定星期几。
// 只翻**无歧义**的常见形态——其余范围/列表仍返回 null（调用方回落原文标自定义），
// 与原「翻不动不猜」纪律一致；扩展理由：工作日 1-5 是运维排期的最高频形态。
function dowRangeLabel(f: string): string | null {
  if (f === '1-5') return '工作日';
  if (f === '0,6' || f === '6,0') return '周末';
  const list = f.split(',');
  if (list.length > 1 && list.every((x) => /^\d$/.test(x) && Number(x) <= 7)) {
    return `每周${list.map((x) => WEEK[Number(x) % 7]).join('、')}`;
  }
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
  // dow 可为 null（范围/列表形态）——只有「工作日/周末/星期列表」这几种无歧义形态放行。
  const dowLabel = dow ? null : dowRangeLabel(dowF);
  if (!min || !hour || !dom || !mon || (!dow && !dowLabel)) return null;
  // 月与日/周必须落在「*」或纯数字上，步进形态不翻（罕见且易翻错）
  if (mon.step || dom.step || dow?.step) return null;

  // 每 N 分钟
  if (min.step && hour.star && !hour.step && dom.star && dow?.star) return `每 ${min.step} 分钟`;
  // 每小时（第 M 分）——hour 步进形态（*/N）归「每 N 小时」，须先排除
  if (hour.star && !hour.step && typeof min.at === 'number' && dom.star && dow?.star) {
    return min.at === 0 ? '每小时整点' : `每小时第 ${min.at} 分`;
  }
  // 分钟必须是指定值才可翻成「某时刻」形态
  if (typeof min.at !== 'number') return null;
  const t = hhmm(hourF, minF);
  // 每天或每 N 小时的固定时刻
  if (dom.star && dow?.star) {
    if (typeof hour.at === 'number') return `每天 ${t}`;
    if (hour.step) return `每 ${hour.step} 小时的第 ${minF} 分`;
  }
  // 每周 X（dow 0-6，0/7=日）
  if (dow && typeof dow.at === 'number' && dom.star && typeof hour.at === 'number') {
    const w = WEEK[dow.at % 7];
    return w ? `每周${w} ${t}` : null;
  }
  // 工作日/周末/星期列表（批618；dow 范围/列表的无歧义形态）
  if (dowLabel && dom.star && typeof hour.at === 'number') {
    return `${dowLabel} ${t}`;
  }
  // 每月 D 日
  if (typeof dom.at === 'number' && dow?.star && typeof hour.at === 'number') {
    return `每月 ${dom.at} 日 ${t}`;
  }
  return null;
}
