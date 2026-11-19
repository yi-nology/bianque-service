// scheduleRule 纯函数表驱动测试（批610）：与 internal/service/automation/schedule_rule_test.go
// 双向钉同一语义——锚点不漂移 / 61 分钟（cron 表达不了的形态）/ 月 31 日跨月跳过 /
// 非法整体拒绝 / 人话摘要逐形态。时间全部走本地分量构造，不依赖机器时区。
import { describe, expect, it } from 'vitest';
import {
  fromWireScheduleRule,
  humanSummaryScheduleRule,
  isScheduleUnit,
  nextRunAfter,
  toWireScheduleRule,
  validateScheduleRule,
  type ScheduleRuleTS,
} from './scheduleRule';
import type { ScheduleRule } from '../types/api';

const d = (y: number, mo: number, day: number, h = 0, mi = 0): Date => new Date(y, mo - 1, day, h, mi, 0, 0);
const unix = (dt: Date): number => Math.floor(dt.getTime() / 1000);

describe('validateScheduleRule（Go Validate 同构，非法整体拒绝）', () => {
  const cases: { name: string; rule: ScheduleRuleTS; want: string | null }[] = [
    { name: 'minute 合法（interval 61）', rule: { unit: 'minute', interval: 61, anchor_at: 1 }, want: null },
    { name: 'hourly 合法', rule: { unit: 'hourly', interval: 2, anchor_at: 1 }, want: null },
    { name: 'daily 合法', rule: { unit: 'daily', interval: 1, hour: 9, minute: 0 }, want: null },
    { name: 'weekly 合法（多 weekday）', rule: { unit: 'weekly', interval: 1, hour: 9, minute: 30, weekdays: [1, 5] }, want: null },
    { name: 'monthly 合法（monthly 上限 1200 带锚点）', rule: { unit: 'monthly', interval: 1200, hour: 9, minute: 0, month_days: [1], anchor_at: 1 }, want: null },
    { name: 'yearly 合法', rule: { unit: 'yearly', interval: 1, hour: 9, minute: 0, months: [1, 6], month_days: [15] }, want: null },
    { name: 'interval 0 拒', rule: { unit: 'daily', interval: 0 }, want: 'interval' },
    { name: 'interval 201 拒（非 monthly 上限 200）', rule: { unit: 'daily', interval: 201 }, want: 'interval' },
    { name: 'interval 1201 拒（monthly 上限 1200）', rule: { unit: 'monthly', interval: 1201, month_days: [1] }, want: 'interval' },
    { name: 'hour 24 拒', rule: { unit: 'daily', interval: 1, hour: 24 }, want: 'hour' },
    { name: 'minute 60 拒', rule: { unit: 'daily', interval: 1, minute: 60 }, want: 'minute' },
    { name: '未知 unit 拒', rule: { unit: 'fortnight', interval: 1 }, want: 'unit' },
    { name: 'monthly_mode 词表外拒', rule: { unit: 'monthly', interval: 1, month_days: [1], monthly_mode: 'weekday' }, want: 'monthly_mode' },
    { name: 'minute 带 hour 拒（锚点步进不适用时刻字段）', rule: { unit: 'minute', interval: 5, anchor_at: 1, hour: 9 }, want: 'minute 单位按锚点步进' },
    { name: 'hourly 带 weekdays 拒', rule: { unit: 'hourly', interval: 1, anchor_at: 1, weekdays: [1] }, want: 'hourly 单位不适用' },
    { name: 'minute 缺 anchor 拒', rule: { unit: 'minute', interval: 5 }, want: 'anchor_at' },
    { name: 'weekly 缺 weekdays 拒', rule: { unit: 'weekly', interval: 1, hour: 9 }, want: 'weekdays' },
    { name: 'weekly weekday 越界拒', rule: { unit: 'weekly', interval: 1, hour: 9, weekdays: [7] }, want: 'weekdays' },
    { name: 'weekly 带 month_days 拒', rule: { unit: 'weekly', interval: 1, hour: 9, weekdays: [1], month_days: [1] }, want: 'weekly 单位不适用' },
    { name: 'monthly 缺 month_days 拒', rule: { unit: 'monthly', interval: 1, hour: 9 }, want: 'month_days' },
    { name: 'monthly 带 months 拒（限定月份用 yearly）', rule: { unit: 'monthly', interval: 1, hour: 9, month_days: [1], months: [2] }, want: 'monthly 单位不适用 months' },
    { name: 'monthly month_day 0 拒', rule: { unit: 'monthly', interval: 1, hour: 9, month_days: [0] }, want: 'month_days' },
    { name: 'yearly 缺 months 拒', rule: { unit: 'yearly', interval: 1, hour: 9, month_days: [1] }, want: 'yearly 单位必填 months' },
    { name: 'yearly 缺 month_days 拒', rule: { unit: 'yearly', interval: 1, hour: 9, months: [2] }, want: 'yearly 单位必填 month_days' },
    { name: 'yearly 带 weekdays 拒', rule: { unit: 'yearly', interval: 1, hour: 9, months: [2], month_days: [1], weekdays: [1] }, want: 'yearly 单位不适用' },
    { name: 'daily 带 weekdays 拒', rule: { unit: 'daily', interval: 1, hour: 9, weekdays: [1] }, want: 'daily 单位不适用' },
    { name: 'daily interval>1 缺 anchor 拒', rule: { unit: 'daily', interval: 2, hour: 9 }, want: 'interval>1 必填 anchor_at' },
    { name: 'monthly interval>1 缺 anchor 拒', rule: { unit: 'monthly', interval: 29, hour: 9, month_days: [1] }, want: 'interval>1 必填 anchor_at' },
    { name: '月 31 日不拦（存在可解月份即合法）', rule: { unit: 'monthly', interval: 1, hour: 9, month_days: [31] }, want: null },
  ];
  it.each(cases)('$name', ({ rule, want }) => {
    const err = validateScheduleRule(rule);
    if (want === null) {
      expect(err).toBeNull();
    } else {
      expect(err).toContain(want);
    }
  });
});

describe('nextRunAfter（Go NextAfter 同构）', () => {
  it('minute 锚点步进不漂移：from 落在两步之间 → 锚点+k×步进', () => {
    const anchor = d(2026, 11, 19, 10, 0);
    const rule: ScheduleRuleTS = { unit: 'minute', interval: 61, anchor_at: unix(anchor) };
    // from=锚点+30 分钟：k=floor(30/61)+1=1 → 锚点+61 分钟（不提前到整点刻度）
    expect(nextRunAfter(rule, new Date(anchor.getTime() + 30 * 60_000))).toEqual(new Date(anchor.getTime() + 61 * 60_000));
    // from=锚点+61 分钟整：严格大于 → 锚点+122 分钟
    expect(nextRunAfter(rule, new Date(anchor.getTime() + 61 * 60_000))).toEqual(new Date(anchor.getTime() + 122 * 60_000));
  });

  it('minute 锚点之前：k<1 归 1（锚点本身不算首拍）', () => {
    const anchor = d(2026, 11, 19, 10, 0);
    const rule: ScheduleRuleTS = { unit: 'minute', interval: 10, anchor_at: unix(anchor) };
    expect(nextRunAfter(rule, new Date(anchor.getTime() - 5 * 60_000))).toEqual(new Date(anchor.getTime() + 10 * 60_000));
  });

  it('hourly 锚点步进', () => {
    const anchor = d(2026, 11, 19, 8, 0);
    const rule: ScheduleRuleTS = { unit: 'hourly', interval: 2, anchor_at: unix(anchor) };
    expect(nextRunAfter(rule, d(2026, 11, 19, 10, 30))).toEqual(d(2026, 11, 19, 12, 0));
  });

  it('daily interval==1 走墙钟：今天时刻已过取明天', () => {
    const rule: ScheduleRuleTS = { unit: 'daily', interval: 1, hour: 9, minute: 0 };
    expect(nextRunAfter(rule, d(2026, 11, 19, 10, 0))).toEqual(d(2026, 11, 20, 9, 0));
    expect(nextRunAfter(rule, d(2026, 11, 19, 8, 59))).toEqual(d(2026, 11, 19, 9, 0));
  });

  it('daily interval>1 锚点步进（每 2 天）：锚点后第 2 天的同一时刻', () => {
    const anchor = d(2026, 11, 19, 9, 0);
    const rule: ScheduleRuleTS = { unit: 'daily', interval: 2, hour: 9, minute: 0, anchor_at: unix(anchor) };
    expect(nextRunAfter(rule, d(2026, 11, 19, 9, 0))).toEqual(d(2026, 11, 21, 9, 0));
    expect(nextRunAfter(rule, d(2026, 11, 20, 12, 0))).toEqual(d(2026, 11, 21, 9, 0));
  });

  it('weekly interval==1：日序扫描取下一命中 weekday（周五也在词表内）', () => {
    const rule: ScheduleRuleTS = { unit: 'weekly', interval: 1, hour: 9, minute: 30, weekdays: [1, 5] };
    // 2026-11-19 是周四：本周五（11-20）09:30 先于下周一
    expect(nextRunAfter(rule, d(2026, 11, 19, 10, 0))).toEqual(d(2026, 11, 20, 9, 30));
    // 周一 08:00（时刻未到）→ 当天 09:30
    expect(nextRunAfter(rule, d(2026, 11, 23, 8, 0))).toEqual(d(2026, 11, 23, 9, 30));
    // 周一 10:00 → 周五 11-27
    expect(nextRunAfter(rule, d(2026, 11, 23, 10, 0))).toEqual(d(2026, 11, 27, 9, 30));
  });

  it('weekly interval>1 锚点步进：锚点周的下一周期（k≥1）起按 weekdays 升序取首个未过期者', () => {
    // 锚点=2026-11-19（周四），每 2 周的周一/周五 09:30。k=1 周期周=12-03 当周：
    // Go nextInWeek 按 weekdays 升序（周一先查）取首个未过期候选——周一 12-07 先于周五 12-04
    // 被命中（与 Go 逐字同构的排序迭代语义，不擅自改时序）。
    const anchor = d(2026, 11, 19, 0, 0);
    const rule: ScheduleRuleTS = { unit: 'weekly', interval: 2, hour: 9, minute: 30, weekdays: [1, 5], anchor_at: unix(anchor) };
    expect(nextRunAfter(rule, d(2026, 11, 20, 12, 0))).toEqual(d(2026, 12, 7, 9, 30));
    // 12-08（周一已过期）→ k=2 周期周=12-17：周一 12-21 先查且未过期
    expect(nextRunAfter(rule, d(2026, 12, 8, 10, 0))).toEqual(d(2026, 12, 21, 9, 30));
  });

  it('monthly 月 31 日：2 月无 31 日跳过，3 月 31 日命中', () => {
    const rule: ScheduleRuleTS = { unit: 'monthly', interval: 1, hour: 9, minute: 0, month_days: [31] };
    expect(nextRunAfter(rule, d(2026, 2, 15, 12, 0))).toEqual(d(2026, 3, 31, 9, 0));
  });

  it('monthly 多日升序：同月内取下一可解日', () => {
    const rule: ScheduleRuleTS = { unit: 'monthly', interval: 1, hour: 9, minute: 0, month_days: [15, 1] };
    expect(nextRunAfter(rule, d(2026, 11, 2, 12, 0))).toEqual(d(2026, 11, 15, 9, 0));
  });

  it('monthly interval>1（每 29 个月）锚点步进：月溢出按 Go AddDate 归一（1-31 + 29 个月 → 7-01）', () => {
    const anchor = d(2026, 1, 31, 9, 0);
    const rule: ScheduleRuleTS = { unit: 'monthly', interval: 29, hour: 9, minute: 0, month_days: [1, 15], anchor_at: unix(anchor) };
    // 锚点+29 个月 = 2028-06-31 → Go time.Date 归一为 2028-07-01（6 月只有 30 天）；
    // 周期月落在 7 月 → 命中 month_days 的 7-01（与后端 schedule_rule.go AddDate 逐字同构）。
    expect(nextRunAfter(rule, d(2026, 1, 31, 9, 0))).toEqual(d(2028, 7, 1, 9, 0));
  });

  it('yearly：跨月取下一命中（months×month_days 升序叉积）', () => {
    const rule: ScheduleRuleTS = { unit: 'yearly', interval: 1, hour: 9, minute: 0, months: [6, 12], month_days: [15] };
    expect(nextRunAfter(rule, d(2026, 7, 1, 0, 0))).toEqual(d(2026, 12, 15, 9, 0));
    expect(nextRunAfter(rule, d(2026, 12, 20, 0, 0))).toEqual(d(2027, 6, 15, 9, 0));
  });

  it('yearly interval>1 锚点步进（每 2 年）', () => {
    const anchor = d(2026, 3, 1, 9, 0);
    const rule: ScheduleRuleTS = { unit: 'yearly', interval: 2, hour: 9, minute: 0, months: [3], month_days: [1], anchor_at: unix(anchor) };
    expect(nextRunAfter(rule, d(2026, 3, 1, 9, 0))).toEqual(d(2028, 3, 1, 9, 0));
  });

  it('无解：仅 2 月 30 日（恒不存在时刻）→ null', () => {
    const rule: ScheduleRuleTS = { unit: 'yearly', interval: 1, hour: 9, minute: 0, months: [2], month_days: [30] };
    expect(nextRunAfter(rule, d(2026, 1, 1, 0, 0))).toBeNull();
  });
});

describe('humanSummaryScheduleRule（Go HumanSummary 同构）', () => {
  const cases: { rule: ScheduleRuleTS; want: string }[] = [
    { rule: { unit: 'minute', interval: 10, anchor_at: 1 }, want: '每 10 分钟' },
    { rule: { unit: 'hourly', interval: 2, anchor_at: 1 }, want: '每 2 小时' },
    { rule: { unit: 'daily', interval: 1, hour: 9, minute: 0 }, want: '每天 09:00' },
    { rule: { unit: 'daily', interval: 2, hour: 9, minute: 0, anchor_at: 1 }, want: '每 2 天 09:00' },
    { rule: { unit: 'weekly', interval: 1, hour: 9, minute: 30, weekdays: [1, 5] }, want: '每周 周一,周五 09:30' },
    { rule: { unit: 'weekly', interval: 2, hour: 9, minute: 0, weekdays: [0], anchor_at: 1 }, want: '每 2 周 周日 09:00' },
    { rule: { unit: 'monthly', interval: 29, hour: 9, minute: 0, month_days: [1, 15], anchor_at: 1 }, want: '每 29 个月的 1,15 日 09:00' },
    { rule: { unit: 'monthly', interval: 1, hour: 9, minute: 0, month_days: [31] }, want: '每月的 31 日 09:00' },
    { rule: { unit: 'yearly', interval: 1, hour: 9, minute: 0, months: [1, 6], month_days: [15] }, want: '每年 1,6 月 15 日 09:00' },
    { rule: { unit: 'nope', interval: 1 }, want: '' },
  ];
  it.each(cases)('$want', ({ rule, want }) => {
    expect(humanSummaryScheduleRule(rule)).toBe(want);
  });
});

describe('wire 形态互转', () => {
  it('toWire 补全缺省分量对齐生成件 ScheduleRule', () => {
    const wire: ScheduleRule = toWireScheduleRule({ unit: 'daily', interval: 1, hour: 9, minute: 30 });
    expect(wire).toEqual({
      unit: 'daily', interval: 1, hour: 9, minute: 30,
      anchor_at: 0, weekdays: [], month_days: [], months: [], monthly_mode: '',
    });
  });

  it('fromWire→toWire 编辑态回填满环', () => {
    const wire: ScheduleRule = {
      unit: 'weekly', interval: 1, hour: 9, minute: 30,
      anchor_at: 0, weekdays: [1, 5], month_days: [], months: [], monthly_mode: '',
    };
    expect(toWireScheduleRule(fromWireScheduleRule(wire))).toEqual(wire);
  });

  it('isScheduleUnit 词表收敛', () => {
    expect(isScheduleUnit('minute')).toBe(true);
    expect(isScheduleUnit('yearly')).toBe(true);
    expect(isScheduleUnit('fortnight')).toBe(false);
  });
});
