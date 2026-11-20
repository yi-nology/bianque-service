// 用户可用面状态（批次六百二十六）：按用户启停插件（包/专家/MCP/技能）。
//
// 单一数据源：/me/asset-surface 的四组视图项（每项带全局启停/管理员天花板/本人开关/
// 锁定位/最终可用）。资产页内嵌开关与「我的插件」专页读同一份 store——两处状态同源，
// 避免"页面里开了、专页还显示关"。
//
// 写面语义：整层全量替换的**禁用集**。前端按"直接禁用"重建集合（继承位不重复写：
// 包被关时包内专家的 self_disabled=true 是派生，不落库——否则包重新启用后专家会
// 残留独立禁用行，语义从"随包"变成"独立关"）。
import { create } from 'zustand';
import type { AssetScopeItemView, AssetSurfaceView } from '../types/api';
import * as api from '../api/assetScope';

export type AssetScopeKind = 'packs' | 'experts' | 'mcps' | 'skills';

export const ASSET_SCOPE_KINDS: readonly AssetScopeKind[] = ['packs', 'experts', 'mcps', 'skills'];

// 禁用集（wire 形态；写面整层替换）。
export interface AssetScopeSets {
  packs: string[];
  experts: string[];
  mcps: string[];
  skills: string[];
}

// 直接禁用键（继承位剔除）：layer=self 用 self_disabled，admin 用 admin_denied。
// 判据：该项被标记 + 其归属包未被同层标记 ⇒ 直接；否则是包级派生。
function directKeys(surface: AssetSurfaceView, kind: AssetScopeKind, layer: 'self' | 'admin'): string[] {
  const field = layer === 'self' ? 'self_disabled' : 'admin_denied';
  const packs = new Map<string, AssetScopeItemView>();
  for (const p of surface.packs ?? []) packs.set(p.key, p);
  return (surface[kind] ?? [])
    .filter((it) => {
      if (!it[field]) return false;
      const pack = it.pack ? packs.get(it.pack) : undefined;
      return !pack?.[field];
    })
    .map((it) => it.key);
}

// BuildSets 按层重建整层禁用集（self=本人开关；admin=管理员天花板）。
export function buildScopeSets(surface: AssetSurfaceView, layer: 'self' | 'admin'): AssetScopeSets {
  return {
    packs: directKeys(surface, 'packs', layer),
    experts: directKeys(surface, 'experts', layer),
    mcps: directKeys(surface, 'mcps', layer),
    skills: directKeys(surface, 'skills', layer),
  };
}

// applyToggle 在**已重建的直接禁用集**上翻一项（不做派生传播：包级继承位本来就不在
// 集合里，翻包只改包键，翻子项只改子项键——避免"关包时把包内专家写成一堆独立禁用行"）。
export function applyToggle(
  sets: AssetScopeSets,
  kind: AssetScopeKind,
  key: string,
  enabled: boolean,
): AssetScopeSets {
  const next = new Set(sets[kind]);
  if (enabled) next.delete(key);
  else next.add(key);
  return { ...sets, [kind]: [...next] };
}

// applyBulk 组级批量：对一组键统一切换（只操作可操作项；调用方先过滤）。
export function applyBulk(
  sets: AssetScopeSets,
  kind: AssetScopeKind,
  keys: string[],
  enabled: boolean,
): AssetScopeSets {
  const next = new Set(sets[kind]);
  for (const k of keys) {
    if (enabled) next.delete(k);
    else next.add(k);
  }
  return { ...sets, [kind]: [...next] };
}

interface AssetScopeState {
  surface: AssetSurfaceView | null;
  loading: boolean;
  load: () => Promise<void>;
  itemOf: (kind: AssetScopeKind, key: string) => AssetScopeItemView | undefined;
  // setSelf 把某项置为"对我启用/关闭"；false=失败（调用方提示）。
  setSelf: (kind: AssetScopeKind, key: string, enabled: boolean) => Promise<boolean>;
  // reload 在资产页挂载时调用（登录态/资产变更后收敛）。
  reset: () => void;
}

export const useAssetScopeStore = create<AssetScopeState>((set, get) => ({
  surface: null,
  loading: false,
  load: async () => {
    if (get().loading) return;
    set({ loading: true });
    try {
      const surface = await api.getMyAssetSurface();
      set({ surface, loading: false });
    } catch {
      // 未登录/服务未装配：静默（资产页不因可用面不可用而整页报错）
      set({ loading: false });
    }
  },
  itemOf: (kind, key) => (get().surface?.[kind] ?? []).find((it) => it.key === key),
  setSelf: async (kind, key, enabled) => {
    const surface = get().surface;
    if (!surface) return false;
    const next = applyToggle(buildScopeSets(surface, 'self'), kind, key, enabled);
    try {
      const saved = await api.setMyAssetScope(next);
      set({ surface: saved });
      return true;
    } catch {
      return false;
    }
  },
  reset: () => set({ surface: null, loading: false }),
}));

// itemBlocked 该项"对我启用"开关是否不可操作（含原因文案）。
// 四类不可操作：基座锁定 / 全局停用 / 管理员禁用 / 归属包被同层关闭。
export function itemBlocked(
  surface: AssetSurfaceView | null,
  it: AssetScopeItemView,
): string | null {
  if (it.locked) return '平台骨架/基座锁定，不可停用';
  if (!it.global_enabled) return '全局已停用（管理员）';
  if (it.admin_denied) return '管理员已对你的账号禁用';
  if (!surface) return null;
  if (it.kind !== 'pack' && it.pack) {
    const pack = (surface.packs ?? []).find((p) => p.key === it.pack);
    if (pack && !pack.effective_enabled) return `归属包 ${it.pack} 已对你不可用`;
  }
  return null;
}