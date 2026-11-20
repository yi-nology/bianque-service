// 用户可用面 store 纯逻辑单测（批次六百二十六）：整层禁用集重建（继承位剔除）/
// 开关翻转 / 阻塞原因。
import { describe, expect, it } from 'vitest';
import type { AssetScopeItemView, AssetSurfaceView } from '../types/api';
import { applyBulk, applyToggle, buildScopeSets, itemBlocked } from './assetScopeStore';

function item(p: Partial<AssetScopeItemView> & { kind: string; key: string }): AssetScopeItemView {
  return {
    kind: p.kind,
    key: p.key,
    label: p.label ?? p.key,
    pack: p.pack ?? '',
    global_enabled: p.global_enabled ?? true,
    admin_denied: p.admin_denied ?? false,
    self_disabled: p.self_disabled ?? false,
    locked: p.locked ?? false,
    effective_enabled: p.effective_enabled ?? true,
  };
}

function surface(p: Partial<AssetSurfaceView>): AssetSurfaceView {
  return { username: 'alice', packs: [], experts: [], mcps: [], skills: [], ...p };
}

describe('assetScopeStore', () => {
  it('buildScopeSets 只写直接禁用（包级继承位不重复落库）', () => {
    const s = surface({
      packs: [item({ kind: 'pack', key: 'os-basics', self_disabled: true, effective_enabled: false })],
      experts: [
        item({ kind: 'expert', key: 'specialists/io-analysis', pack: 'os-basics', self_disabled: true, effective_enabled: false }),
        item({ kind: 'expert', key: 'specialists/k8s-health', pack: 'os-basics', self_disabled: true, effective_enabled: false }),
        item({ kind: 'expert', key: 'imports/argus-review-analyst', pack: 'argus-review', self_disabled: true, effective_enabled: false }),
      ],
      skills: [item({ kind: 'skill', key: 'k8s-node-diagnosis', pack: 'os-basics', self_disabled: true, effective_enabled: false })],
    });
    const sets = buildScopeSets(s, 'self');
    expect(sets.packs).toEqual(['os-basics']);
    // os-basics 下的两项是包级派生 ⇒ 不写；argus 的是直接禁用 ⇒ 写。
    expect(sets.experts).toEqual(['imports/argus-review-analyst']);
    expect(sets.skills).toEqual([]);
  });

  it('buildScopeSets admin 层用 admin_denied', () => {
    const s = surface({
      packs: [item({ kind: 'pack', key: 'argus-review', admin_denied: true, effective_enabled: false })],
      mcps: [item({ kind: 'mcp', key: 'argus', pack: 'argus-review', admin_denied: true, effective_enabled: false })],
    });
    const sets = buildScopeSets(s, 'admin');
    expect(sets.packs).toEqual(['argus-review']);
    expect(sets.mcps).toEqual([]);
  });

  it('applyToggle 在直接禁用集上增删，不传播包级派生', () => {
    const base = { packs: ['os-basics'], experts: ['imports/argus-review-analyst'], mcps: [], skills: [] };
    const off = applyToggle(base, 'experts', 'specialists/k8s-health', false);
    expect(off.experts).toContain('specialists/k8s-health');
    // 关包只动包键（包内专家不写成独立禁用行）。
    const packOff = applyToggle(base, 'packs', 'argus-review', false);
    expect(packOff.packs).toContain('argus-review');
    expect(packOff.experts).toEqual(['imports/argus-review-analyst']);
    // 开回来只删该键。
    const on = applyToggle(base, 'experts', 'imports/argus-review-analyst', true);
    expect(on.experts).toEqual([]);
  });

  it('applyBulk 对一组键统一切换', () => {
    const base = { packs: [], experts: ['a', 'b'], mcps: [], skills: [] };
    expect(applyBulk(base, 'experts', ['a', 'c'], false).experts.sort()).toEqual(['a', 'b', 'c']);
    expect(applyBulk(base, 'experts', ['a', 'z'], true).experts).toEqual(['b']);
  });

  it('itemBlocked 区分锁定/全局停用/管理员禁用/包级不可用', () => {
    const s = surface({
      packs: [item({ kind: 'pack', key: 'os-basics', self_disabled: true, effective_enabled: false })],
    });
    expect(itemBlocked(s, item({ kind: 'expert', key: 'x', locked: true }))).toContain('基座锁定');
    expect(itemBlocked(s, item({ kind: 'expert', key: 'x', global_enabled: false }))).toContain('全局已停用');
    expect(itemBlocked(s, item({ kind: 'expert', key: 'x', admin_denied: true }))).toContain('管理员');
    expect(itemBlocked(s, item({ kind: 'expert', key: 'x', pack: 'os-basics' }))).toContain('归属包');
    expect(itemBlocked(s, item({ kind: 'expert', key: 'x', pack: 'argus-review' }))).toBeNull();
  });
});