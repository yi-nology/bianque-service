// 资产页纯函数（完整版规划 Phase E）：成熟度总览统计 / provides 归属 / 弃用剩余天数 /
// reload impact 分组。只做数据变换不触 React——vitest 直测。
import type { ReloadImpactView, SkillView } from '../types/api';

// ── 成熟度总览（名册顶栏统计）──
export interface MaturityStats {
  experimental: number;
  stable: number;
  frozen: number;
  deprecated: number;
}

export function maturityStats(rows: SkillView[]): MaturityStats {
  const out: MaturityStats = { experimental: 0, stable: 0, frozen: 0, deprecated: 0 };
  for (const r of rows) {
    if (r.maturity && r.maturity in out) out[r.maturity as keyof MaturityStats] += 1;
  }
  return out;
}

// ── provides 归属：能力标签 → 声明它的技能名列表（跨技能重复=人工选型提示）──
export function providesOwners(rows: SkillView[]): Record<string, string[]> {
  const out: Record<string, string[]> = {};
  for (const r of rows) {
    for (const p of r.provides ?? []) {
      (out[p] ??= []).push(r.name);
    }
  }
  return out;
}

// ── 弃用窗口剩余天数：remove_after 当日结束算未过期；次日 00:00 起剩余 0──
export function deprecationDaysLeft(removeAfter: string | undefined, now: Date = new Date()): number | null {
  if (!removeAfter) return null;
  const end = Date.parse(`${removeAfter}T23:59:59`);
  if (Number.isNaN(end)) return null;
  return Math.max(0, Math.ceil((end - now.getTime()) / 86_400_000));
}

// ── reload impact 分组（影响面 Drawer；固定顺序、空组剔除）──
export interface ImpactSection {
  type: string;
  title: string;
  items: ReloadImpactView[];
}

const IMPACT_TITLES: Record<string, string> = {
  skill_version_changed: '技能版本跃迁',
  skill_maturity_changed: '成熟度跃迁',
  deprecation: '进入弃用',
  tools_changed: '工具面增减',
  refs_changed: '技能引用变化',
};

export function impactTitle(type: string): string {
  return IMPACT_TITLES[type] ?? type;
}

export function groupImpacts(impact: ReloadImpactView[]): ImpactSection[] {
  const order = ['skill_version_changed', 'skill_maturity_changed', 'deprecation', 'tools_changed', 'refs_changed'];
  const byType: Record<string, ReloadImpactView[]> = {};
  for (const im of impact ?? []) {
    (byType[im.type] ??= []).push(im);
  }
  return order
    .filter((t) => byType[t]?.length)
    .map((t) => ({ type: t, title: impactTitle(t), items: byType[t] }));
}
