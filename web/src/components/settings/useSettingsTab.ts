// 设置页 Tab 路由 hook：hash 深链读写 + 角色钳制（不可见段回落外观）。
import { useEffect, useState } from 'react';
import { SETTINGS_TAB_KEYS, visibleSettingsTabs } from '../../routes';
import type { AssetView } from '../../routes';
import type { Role } from '../../store/authStore';

// ── Tab 注册与 hash 深链（#/settings?tab=<key>；非法/缺省回落外观）──
// 资产段 Tab 键=routes 的 SETTINGS_TAB_KEYS（能力/集成/管理三段）；基础五键保持
// 860px 表单列（外观/账户/模型/治理/通知）。
type BaseTab = 'appearance' | 'account' | 'model' | 'governance' | 'notify';
export type SettingsTab = BaseTab | AssetView;

const PERSONAL_TABS: BaseTab[] = ['appearance', 'account'];
const ADMIN_TABS: BaseTab[] = ['model', 'governance', 'notify'];
const BASE_TABS: readonly string[] = [...PERSONAL_TABS, ...ADMIN_TABS, ...SETTINGS_TAB_KEYS];

function readTab(): SettingsTab {
  try {
    const m = window.location.hash.match(/[?&]tab=([a-z]+)/);
    if (m && BASE_TABS.includes(m[1])) {
      return m[1] as SettingsTab;
    }
  } catch {
    /* hash 不可读时落缺省 */
  }
  return 'appearance';
}

export function useSettingsTab(role: Role): { activeTab: SettingsTab; switchTab: (key: SettingsTab) => void } {
  const [tab, setTab] = useState<SettingsTab>(readTab);

  // 深链/前进后退同步：hash 变化回读 tab（navigate 写 #/settings 无 query 时回落外观）。
  useEffect(() => {
    const onHash = () => setTab(readTab());
    window.addEventListener('hashchange', onHash);
    return () => window.removeEventListener('hashchange', onHash);
  }, []);

  const switchTab = (key: SettingsTab) => {
    const target = `#/settings?tab=${key}`;
    if (window.location.hash !== target) window.location.hash = target;
    else setTab(key);
  };

  // 角色钳制：深链到当前角色不可见的段（平台段非 admin、adminOnly 资产段非 admin）
  // 时回落外观——菜单里同样不渲染这些项，两侧规则同源（visibleSettingsTabs）。
  const allowedTabs: readonly string[] = role === 'admin'
    ? BASE_TABS
    : [...PERSONAL_TABS, ...visibleSettingsTabs(role)];
  const activeTab: SettingsTab = allowedTabs.includes(tab) ? tab : 'appearance';

  return { activeTab, switchTab };
}
