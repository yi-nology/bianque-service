// 资产页纯函数单测：成熟度统计（未知成熟度不计）/ provides 归属（跨技能重复暴露）/
// 弃用剩余天数（当日结束算未过期、次日 0、非法 null）/ impact 分组（固定顺序、空组剔除、未知类型归一）。
import { describe, expect, it } from 'vitest';
import { deprecationDaysLeft, groupImpacts, maturityStats, providesOwners } from './assetView';
import type { ReloadImpactView, SkillView } from '../types/api';

function skill(partial: Partial<SkillView>): SkillView {
  return {
    name: 'x', description: '', mode: 'static', source: 'p', used_by: [],
    version: '', maturity: '', requires_mcp: [],
    deprecated: { replaced_by: '', remove_after: '' },
    provides: [],
    ...partial,
  };
}

describe('maturityStats', () => {
  it('按四级计数，未知成熟度不计入', () => {
    const rows = [
      skill({ name: 'a', maturity: 'stable' }),
      skill({ name: 'b', maturity: 'frozen' }),
      skill({ name: 'c', maturity: 'deprecated' }),
      skill({ name: 'd', maturity: 'stable' }),
      skill({ name: 'e', maturity: undefined }),
      skill({ name: 'f', maturity: 'weird' }),
    ];
    expect(maturityStats(rows)).toEqual({ experimental: 0, stable: 2, frozen: 1, deprecated: 1 });
  });
});

describe('providesOwners', () => {
  it('能力标签归属；重复声明暴露多实现', () => {
    const rows = [
      skill({ name: 'ssh', provides: ['detect'] }),
      skill({ name: 'ids', provides: ['detect', 'audit'] }),
    ];
    expect(providesOwners(rows)).toEqual({ detect: ['ssh', 'ids'], audit: ['ids'] });
  });
  it('无 provides 不产生键', () => {
    expect(providesOwners([skill({ name: 'plain' })])).toEqual({});
  });
});

describe('deprecationDaysLeft', () => {
  const now = new Date('2026-09-11T10:00:00');
  it('ceil 语义：窗口末日整天（含当天，不足一天按一天）', () => {
    expect(deprecationDaysLeft('2026-09-11', now)).toBe(1);
  });
  it('跨天含零头向上取整', () => {
    expect(deprecationDaysLeft('2026-09-21', now)).toBe(11);
  });
  it('已过期钳为 0', () => {
    expect(deprecationDaysLeft('2026-01-01', now)).toBe(0);
  });
  it('缺失/非法返回 null', () => {
    expect(deprecationDaysLeft(undefined, now)).toBeNull();
    expect(deprecationDaysLeft('not-a-date', now)).toBeNull();
  });
});

describe('groupImpacts', () => {
  it('固定顺序分组，空组剔除', () => {
    const impact: ReloadImpactView[] = [
      { type: 'refs_changed', skill: '', expert: 'e1', server: '', from: '', to: '', used_by: [], tools_added: [], tools_removed: ['s1'] },
      { type: 'skill_version_changed', skill: 's1', expert: '', server: '', from: '1.0.0', to: '1.1.0', used_by: [], tools_added: [], tools_removed: [] },
      { type: 'deprecation', skill: 's2', expert: '', server: '', from: '', to: '2026-12-31', used_by: [], tools_added: [], tools_removed: [] },
    ];
    expect(groupImpacts(impact).map((g) => g.type)).toEqual([
      'skill_version_changed',
      'deprecation',
      'refs_changed',
    ]);
    expect(groupImpacts(impact)[0].title).toBe('技能版本跃迁');
  });
  it('未知类型不出现在分组（类型受控于服务端枚举）', () => {
    expect(groupImpacts([{ type: 'future_kind', skill: '', expert: '', server: '', from: '', to: '', used_by: [], tools_added: [], tools_removed: [] }])).toEqual([]);
  });
  it('空输入返回空', () => {
    expect(groupImpacts([])).toEqual([]);
  });
});
