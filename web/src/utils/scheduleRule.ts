// schedule_rule 权威调度规则的 TS 纯函数（批610，与 internal/service/automation/schedule_rule.go
// 同构——同一份 Validate/NextAfter/HumanSummary 语义在浏览器侧落地）：编辑页 builder 实时校验、
// 列表卡调度摘要、下次运行预览共用本模块，前后端判定面单一事实源（后端仍是权威，这里是同构镜像，
// 漂移由 scheduleRule.test.ts 表驱动用例 + 后端 schedule_rule_test.go 双向钉住）。
//
// 语义要点（与 Go 版头注一致）：
// - 锚点步进：minute/hourly 从 anchor_at 起算 k×步进（k≥1，严格大于 from）；interval>1 的
//   日/周/月/年单位同样锚点步进；interval==1 的日历单位扫本地墙钟。
// - 日历加法走 JS Date 组件构造（new Date(y, m, d) 越界自动归一）——与 Go time.Date 的
//   越界归一语义同向（2 月 30 日 → 3 月 2 日），candidateOn 再显式校验「日/月未被归一」。
// - 无解（如仅 2 月 30 日类恒不存在时刻）返回 null，调用方显式显形，不静默。
import type { ScheduleRule } from '../types/api';
import { describeCron } from './cron';
import { fmtDateTime } from './datetime';

// builder 面类型：字段全可选（编辑表单逐字段触碰），提交前经 toWire 补全成生成件 ScheduleRule。
// unit 保留 string 宽型——校验函数负责收敛词表，表单 Segmented 只产出词表内值。
export interface ScheduleRuleTS {
  unit: string;
  interval: number;
  hour?: number;
  minute?: number;
  anchor_at?: number;
  weekdays?: number[];
  month_days?: number[];
  months?: number[];
  monthly_mode?: string;
}

// 词表（与 Go Unit* 常量同值）。
export const SCHEDULE_UNITS = ['minute', 'hourly', 'daily', 'weekly', 'monthly', 'yearly'] as const;
const UNIT_SET = new Set<string>(SCHEDULE_UNITS);

// NextAfter 候选搜索步数上限（与 Go scheduleSearchBound 同值）：月度 interval≤1200 ⇒
// 4096 个月 ≈ 341 年，覆盖全部合法规则。
const SEARCH_BOUND = 4096;

const pad2 = (n: number) => String(n).padStart(2, '0');

const WEEKDAY_NAMES = ['周日', '周一', '周二', '周三', '周四', '周五', '周六'];

function sortedCopy(xs?: number[]): number[] {
  return [...(xs ?? [])].sort((a, b) => a - b);
}

// candidateOn 指定日期上的触发时刻；该日期不存在（2 月 30 等）返回 null——
// 靠「构造后日/月未被归一」判定，等价 Go candidateOn 的 Day()/Month() 回读校验。
function candidateOn(r: ScheduleRuleTS, year: number, month: number, day: number): Date | null {
  if (month < 1 || month > 12 || day < 1 || day > 31) return null;
  const c = new Date(year, month - 1, day, r.hour ?? 0, r.minute ?? 0, 0, 0);
  if (c.getDate() !== day || c.getMonth() !== month - 1) return null;
  return c;
}

// addCalendar 日历分量加法（Go AddDate 同语义）：day 越界由 Date 构造归一进位下月，
// 与 Go time.Date 归一方向一致；从分量构造不涉及时长，DST 边界不失真。
function addCalendar(base: Date, years: number, months: number, days: number): Date {
  const y = base.getFullYear() + years;
  const mo = base.getMonth() + months;
  const yy = y + Math.floor(mo / 12);
  const mm = ((mo % 12) + 12) % 12;
  return new Date(yy, mm, base.getDate() + days, base.getHours(), base.getMinutes(), base.getSeconds(), base.getMilliseconds());
}

const addDays = (base: Date, days: number): Date => addCalendar(base, 0, 0, days);
const addMonths = (base: Date, months: number): Date => addCalendar(base, 0, months, 0);

// validateScheduleRule 单位/步进/时间域/字段适用面整体校验（Go Validate 同构）。
// 返回错误文案（null=合法）。月日跨月合法性（如 31 日）不在此拦——由 nextRunAfter 的
// 无解返回兜住（存在任一可解月份即合法）。
export function validateScheduleRule(r: ScheduleRuleTS): string | null {
  const intervalMax = r.unit === 'monthly' ? 1200 : 200; // ZCode 边界：月度规则最多间隔 1200 个月
  if (!Number.isInteger(r.interval) || r.interval < 1 || r.interval > intervalMax) {
    return `schedule_rule 非法: interval 须为 1..${intervalMax}（收到 ${r.interval}）`;
  }
  const hour = r.hour ?? 0;
  const minute = r.minute ?? 0;
  if (hour < 0 || hour > 23) return `schedule_rule 非法: hour 须为 0..23（收到 ${hour}）`;
  if (minute < 0 || minute > 59) return `schedule_rule 非法: minute 须为 0..59（收到 ${minute}）`;
  const monthlyMode = r.monthly_mode ?? '';
  if (monthlyMode !== '' && monthlyMode !== 'date') {
    return `schedule_rule 非法: monthly_mode 仅支持 date（v1，收到 "${monthlyMode}"）`;
  }
  const extra = (r.weekdays?.length ?? 0) + (r.month_days?.length ?? 0) + (r.months?.length ?? 0);
  switch (r.unit) {
    case 'minute':
    case 'hourly':
      // 锚点步进单位：时刻字段无意义，带了即拒（静默忽略会把「配了但没生效」变成常态）。
      if (hour !== 0 || minute !== 0) return `schedule_rule 非法: ${r.unit} 单位按锚点步进，不适用 hour/minute`;
      if (extra > 0) return `schedule_rule 非法: ${r.unit} 单位不适用 weekdays/month_days/months`;
      if (!r.anchor_at || r.anchor_at <= 0) return `schedule_rule 非法: ${r.unit} 单位必填 anchor_at（锚点起算）`;
      break;
    case 'daily':
      if (extra > 0 || monthlyMode !== '') return 'schedule_rule 非法: daily 单位不适用 weekdays/month_days/months/monthly_mode';
      break;
    case 'weekly': {
      const wds = r.weekdays ?? [];
      if (wds.length === 0) return 'schedule_rule 非法: weekly 单位必填 weekdays（0=周日..6=周六）';
      for (const d of wds) {
        if (d < 0 || d > 6) return `schedule_rule 非法: weekdays 须为 0..6（收到 ${d}）`;
      }
      if ((r.month_days?.length ?? 0) + (r.months?.length ?? 0) > 0 || monthlyMode !== '') {
        return 'schedule_rule 非法: weekly 单位不适用 month_days/months/monthly_mode';
      }
      break;
    }
    case 'monthly': {
      const mds = r.month_days ?? [];
      if (mds.length === 0) return 'schedule_rule 非法: monthly 单位必填 month_days（1..31）';
      for (const d of mds) {
        if (d < 1 || d > 31) return `schedule_rule 非法: month_days 须为 1..31（收到 ${d}）`;
      }
      if ((r.months?.length ?? 0) > 0) {
        return 'schedule_rule 非法: monthly 单位不适用 months（month_days 已必填；限定月份用 yearly）';
      }
      break;
    }
    case 'yearly': {
      const mos = r.months ?? [];
      if (mos.length === 0) return 'schedule_rule 非法: yearly 单位必填 months（1..12）';
      for (const m of mos) {
        if (m < 1 || m > 12) return `schedule_rule 非法: months 须为 1..12（收到 ${m}）`;
      }
      const mds = r.month_days ?? [];
      if (mds.length === 0) return 'schedule_rule 非法: yearly 单位必填 month_days（1..31）';
      for (const d of mds) {
        if (d < 1 || d > 31) return `schedule_rule 非法: month_days 须为 1..31（收到 ${d}）`;
      }
      if ((r.weekdays?.length ?? 0) > 0 || monthlyMode !== '') {
        return 'schedule_rule 非法: yearly 单位不适用 weekdays/monthly_mode';
      }
      break;
    }
    default:
      return `schedule_rule 非法: unit 须为 minute|hourly|daily|weekly|monthly|yearly（收到 "${r.unit}"）`;
  }
  // interval>1 一律锚点步进（日/周/月/年同款）；interval==1 的日历单位忽略锚点。
  if (r.interval > 1 && (!r.anchor_at || r.anchor_at <= 0)) {
    return 'schedule_rule 非法: interval>1 必填 anchor_at（锚点步进起算）';
  }
  return null;
}

// nextRunAfter 权威下次触发时刻：严格大于 from 的下一候选（Go NextAfter 同构）。
// 锚点步进单位取 anchor+k×步进（k≥1）；interval==1 的日历单位扫墙钟。无解返回 null。
export function nextRunAfter(r: ScheduleRuleTS, from: Date): Date | null {
  switch (r.unit) {
    case 'minute':
      return nextAnchoredDuration(r, from, r.interval * 60_000);
    case 'hourly':
      return nextAnchoredDuration(r, from, r.interval * 3_600_000);
  }
  const anchor = r.anchor_at ? new Date(r.anchor_at * 1000) : null;
  const interval = r.interval;
  switch (r.unit) {
    case 'daily': {
      if (interval > 1 && anchor) {
        for (let k = 1; k <= SEARCH_BOUND; k++) {
          const d = addCalendar(anchor, 0, 0, k * interval);
          const c = candidateOn(r, d.getFullYear(), d.getMonth() + 1, d.getDate());
          if (c && c.getTime() > from.getTime()) return c;
        }
        break;
      }
      for (let k = 0; k <= SEARCH_BOUND; k++) {
        const d = addDays(from, k);
        const c = candidateOn(r, d.getFullYear(), d.getMonth() + 1, d.getDate());
        if (c && c.getTime() > from.getTime()) return c;
      }
      break;
    }
    case 'weekly': {
      if (interval > 1 && anchor) {
        for (let k = 1; k <= SEARCH_BOUND; k++) {
          const w = addDays(anchor, 7 * k * interval);
          const c = nextInWeek(r, w, from);
          if (c) return c;
        }
        break;
      }
      const wds = sortedCopy(r.weekdays);
      for (let k = 0; k <= SEARCH_BOUND * 7; k++) {
        const d = addDays(from, k);
        if (!wds.includes(d.getDay())) continue;
        const c = candidateOn(r, d.getFullYear(), d.getMonth() + 1, d.getDate());
        if (c && c.getTime() > from.getTime()) return c;
      }
      break;
    }
    case 'monthly': {
      const mds = sortedCopy(r.month_days);
      for (let k = 1; k <= SEARCH_BOUND; k++) {
        let m: Date;
        if (interval > 1 && anchor) {
          m = addMonths(anchor, k * interval);
        } else {
          m = addMonths(from, k - 1);
        }
        for (const d of mds) {
          const c = candidateOn(r, m.getFullYear(), m.getMonth() + 1, d);
          if (c && c.getTime() > from.getTime()) return c;
        }
      }
      break;
    }
    case 'yearly': {
      const mos = sortedCopy(r.months);
      const mds = sortedCopy(r.month_days);
      for (let k = 1; k <= SEARCH_BOUND; k++) {
        let y: number;
        if (interval > 1 && anchor) {
          y = anchor.getFullYear() + k * interval;
        } else {
          y = from.getFullYear() + k - 1;
        }
        for (const mo of mos) {
          for (const d of mds) {
            const c = candidateOn(r, y, mo, d);
            if (c && c.getTime() > from.getTime()) return c;
          }
        }
      }
      break;
    }
  }
  return null;
}

// nextAnchoredDuration 锚点等差步进（minute/hourly）：k=floor((from-anchor)/step)+1
// （下取整+1 保证严格大于 from；k≥1：锚点本身不算首拍）。锚点缺失（校验应已拦）按无解。
function nextAnchoredDuration(r: ScheduleRuleTS, from: Date, stepMs: number): Date | null {
  if (!r.anchor_at || r.anchor_at <= 0) return null;
  const anchorMs = r.anchor_at * 1000;
  let k = Math.floor((from.getTime() - anchorMs) / stepMs) + 1;
  if (k < 1) k = 1;
  return new Date(anchorMs + k * stepMs);
}

// nextInWeek 周起点 w 所在周内的下一候选（锚点步进 weekly 用；周内按 weekdays 升序）。
function nextInWeek(r: ScheduleRuleTS, w: Date, from: Date): Date | null {
  for (const wd of sortedCopy(r.weekdays)) {
    const offset = (wd - w.getDay() + 7) % 7;
    const d = addDays(w, offset);
    const c = candidateOn(r, d.getFullYear(), d.getMonth() + 1, d.getDate());
    if (c && c.getTime() > from.getTime()) return c;
  }
  return null;
}

// humanSummaryScheduleRule 中文调度摘要（列表卡/编辑页明示；schedule_rule 非空时的首选展示）。
// 与 Go HumanSummary 逐形态对齐：每 10 分钟 / 每天 09:00 / 每周 周一,周五 09:30 /
// 每 29 个月的 1,15 日 09:00。未知单位返回空串（调用方回落 cron 描述）。
export function humanSummaryScheduleRule(r: ScheduleRuleTS): string {
  const hm = `${pad2(r.hour ?? 0)}:${pad2(r.minute ?? 0)}`;
  const every = (one: string, noun: string) => (r.interval === 1 ? one : `每 ${r.interval} ${noun}`);
  const name = (nums: number[] | undefined, names: string[] | null): string =>
    sortedCopy(nums)
      .map((n) => (names ? (names[n] ?? String(n)) : String(n)))
      .join(',');
  switch (r.unit) {
    case 'minute':
      return `每 ${r.interval} 分钟`;
    case 'hourly':
      return `每 ${r.interval} 小时`;
    case 'daily':
      return `${every('每天', '天')} ${hm}`;
    case 'weekly':
      return `${every('每周', '周')} ${name(r.weekdays, WEEKDAY_NAMES)} ${hm}`;
    case 'monthly':
      return `${every('每月', '个月')}的 ${name(r.month_days, null)} 日 ${hm}`;
    case 'yearly':
      return `${every('每年', '年')} ${name(r.months, null)} 月 ${name(r.month_days, null)} 日 ${hm}`;
    default:
      return '';
  }
}

// toWire builder 形态 → 生成件 ScheduleRule（提交 updateAutomation 用）：缺省分量补零值，
// 字段集与 IDL 生成件完全对齐（禁手编 types/api——这里是消费生成件类型，不是改它）。
export function toWireScheduleRule(r: ScheduleRuleTS): ScheduleRule {
  return {
    unit: r.unit,
    interval: r.interval,
    hour: r.hour ?? 0,
    minute: r.minute ?? 0,
    anchor_at: r.anchor_at ?? 0,
    weekdays: r.weekdays ?? [],
    month_days: r.month_days ?? [],
    months: r.months ?? [],
    monthly_mode: r.monthly_mode ?? '',
  };
}

// fromWire 生成件 ScheduleRule → builder 形态（编辑态回填）：直接透传（字段名同构）。
export function fromWireScheduleRule(r: ScheduleRule): ScheduleRuleTS {
  return { ...r };
}

// isScheduleUnit 词表收敛（表单 Segmented / 外部值防裸串）。
export function isScheduleUnit(unit: string): boolean {
  return UNIT_SET.has(unit);
}

// ── 列表卡调度摘要（批610）──

// summarizeAutomationSchedule 定时任务卡的调度摘要（单源，列表卡/详情共用）：
// schedule_rule 权威（人话摘要）→ cron 人话（describeCron）→ 自定义原串 → 一次性任务。
export function summarizeAutomationSchedule(a: {
  schedule_rule?: ScheduleRule | null;
  trigger_type?: string;
  cron_expr?: string;
  run_at?: string;
}): string {
  if (a.schedule_rule) {
    const s = humanSummaryScheduleRule(fromWireScheduleRule(a.schedule_rule));
    if (s) return s;
  }
  if (a.trigger_type && a.trigger_type !== 'cron') {
    return `一次性 @ ${fmtDateTime(a.run_at ?? '')}`;
  }
  const plain = describeCron(a.cron_expr ?? '');
  if (plain) return plain;
  return a.cron_expr ? `${a.cron_expr}（自定义）` : '自定义';
}
