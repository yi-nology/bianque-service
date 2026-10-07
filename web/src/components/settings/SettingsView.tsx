// 设置页壳（spec 2026-09-20-console-settings-page；批次一百零五左 Tab 分层，一百二十五收编侧栏平台/管理十二项为三段资产 Tab）：
// Tab 聚合 + hash 深链/角色钳制（useSettingsTab）+ 左菜单 + 资产段十二视图 ASSET_PANES 全宽嵌入；治理/通知两 Tab
// 共用的 form 实例与保存在本壳（跨 pane 共享留在壳），个人段与模型/治理/通知内容在 panes/。
import { App as AntApp, Form, Menu } from 'antd';
import type { MenuProps } from 'antd';
import { ApiOutlined, NotificationOutlined, SafetyCertificateOutlined, SkinOutlined, UserOutlined } from '@ant-design/icons';
import type { ComponentType } from 'react';
import { useEffect, useState } from 'react';
import { getGovernanceSettings, updateGovernanceSettings, type UpdateGovernanceSettingsReq } from '../../api/settings';
import type { GovernanceSettingsView } from '../../types/api';
import { errMsg } from '../../api/client';
import { useAuthStore } from '../../store/authStore';
import { routeLabel, ROUTES, subOf, visibleSettingsTabs } from '../../routes';
import { NAV_ICONS } from '../layout/navIcons';
import { ExpertsView } from '../experts/ExpertsView';
import { PluginsView } from '../plugins/PluginsView';
import { ImView } from '../im/ImView';
import { WebhooksView } from '../admin/WebhooksView';
import { TicketsView } from '../admin/TicketsView';
import { MemoryView } from '../memory/MemoryView';
import { CredentialsView } from '../credentials/CredentialsView';
import { AccessLogsView } from '../admin/AccessLogsView';
import { InvitesView } from '../admin/InvitesView';
import { TeamsView } from '../admin/TeamsView';
import { EvalsView } from '../admin/EvalsView';
import { useSettingsTab } from './useSettingsTab';
import type { SettingsTab } from './useSettingsTab';
import { AppearancePane } from './panes/AppearancePane';
import { AccountPane } from './panes/AccountPane';
import { LlmPane } from './panes/LlmPane';
import { GovernancePane } from './panes/GovernancePane';
import { NotifyPane } from './panes/NotifyPane';

// 资产段视图映射：键集=SETTINGS_TAB_KEYS，与 routes 注册表一一对应（批次一百二十五）。
// chains 已于批次一百七十二撤出设置页（并入侧栏「工作流」面），旧 ?tab=chains 深链重定向。
const ASSET_PANES: Record<string, ComponentType> = {
  experts: ExpertsView,
  plugins: PluginsView,
  im: ImView,
  webhooks: WebhooksView,
  tickets: TicketsView,
  memory: MemoryView,
  credentials: CredentialsView,
  accesslogs: AccessLogsView,
  invites: InvitesView,
  teams: TeamsView,
  evals: EvalsView,
};

// 治理/通知提交载荷（数值 0/空串=回落文件基座）。
function toGovPayload(v: Record<string, any>): UpdateGovernanceSettingsReq {
  return {
    session_timeout_minutes: v.session_timeout_minutes ?? 0,
    step_timeout_seconds: v.step_timeout_seconds ?? 0,
    approval_timeout_minutes: v.approval_timeout_minutes ?? 0,
    require_separate_approver: !!v.require_separate_approver,
    fast_track_enabled: !!v.fast_track_enabled,
    fast_track_timeout_minutes: v.fast_track_timeout_minutes ?? 0,
    fast_track_max_risk: v.fast_track_max_risk ?? 0,
    chain_allow_execute: !!v.chain_allow_execute,
    judge_enabled: !!v.judge_enabled,
    notify_url: (v.notify_url ?? '').trim(),
    notify_channel: (v.notify_channel ?? '').trim(),
    notify_base_url: (v.notify_base_url ?? '').trim(),
    session_reports: !!v.session_reports,
    semantic_enabled: !!v.semantic_enabled,
    semantic_min_score: v.semantic_min_score ?? 0,
    websearch_base_url: (v.websearch_base_url ?? '').trim(),
    websearch_top_k: v.websearch_top_k ?? 0,
  };
}

export function SettingsView() {
  const { message } = AntApp.useApp();
  const role = useAuthStore((s) => s.role);
  const isAdmin = role === 'admin';
  const { activeTab, switchTab } = useSettingsTab(role);
  // 资产段当前 Tab 对应的视图组件（基础五键为 undefined → 走 860px 表单列）。
  const AssetPane: ComponentType | undefined = ASSET_PANES[activeTab];

  // 旧链页深链兜底（批次一百七十二）：#/settings?tab=chains 书签/外链重定向到工作流面。
  // 读原始 hash 而非 activeTab——chains 已不在 SettingsTab 集合，useSettingsTab 会先钳制
  // 成外观，比较 activeTab 永远踩空。
  useEffect(() => {
    if (/[?&]tab=chains(&|$)/.test(window.location.hash)) {
      window.location.hash = '#/workflows?tab=flows';
    }
  }, [activeTab]);

  // 治理/通知两个 Tab 共用同一 form 实例（Form component={false} 无 DOM 包裹）：
  // 未挂载 Tab 的字段值仍在 form store，任一 Tab 保存都是整份治理载荷（语义与单页版一致）。
  const [govForm] = Form.useForm();
  const [gov, setGov] = useState<GovernanceSettingsView | null>(null);
  const [govSaving, setGovSaving] = useState(false);

  // 治理配置按角色门控拉取：非 admin 不发必然 403 的请求（bootstrap 异步恢复 admin 身份
  // 后本 effect 随 role 重跑补拉；后端 requireAdmin 兜底不变）。
  useEffect(() => {
    if (role !== 'admin') return;
    void getGovernanceSettings()
      .then((g) => {
        setGov(g);
        govForm.setFieldsValue(g);
      })
      .catch((e) => message.error(errMsg(e, '读取治理设置失败')));
  }, [role, govForm]); // eslint-disable-line react-hooks/exhaustive-deps

  const saveGov = () => {
    setGovSaving(true);
    void updateGovernanceSettings(toGovPayload(govForm.getFieldsValue()))
      .then((r) => {
        setGov(r.settings);
        govForm.setFieldsValue(r.settings);
        message.success('已保存并热生效');
      })
      .catch((e) => message.error(errMsg(e, '保存失败')))
      .finally(() => setGovSaving(false));
  };

  // 资产段菜单（批次一百二十五）：小标题=routes 的 sub（能力/集成/管理），条目=
  // visibleSettingsTabs(role)——与旧侧栏可见性规则同源（匿名整段不可见/非 admin 隐
  // adminOnly 项）；skills/mcp 仍在 HIDDEN_NAV（插件市场页内嵌 Tab）。
  const assetGroupItems: MenuProps['items'] = (['能力', '集成', '管理'] as const)
    .map((sub) => ({
      sub,
      keys: visibleSettingsTabs(role).filter((k) => subOf(ROUTES.find((r) => r.key === k)!) === sub),
    }))
    .filter((g) => g.keys.length > 0)
    .map((g) => ({
      key: `g-asset-${g.sub}`,
      type: 'group' as const,
      label: g.sub,
      children: g.keys.map((k) => ({ key: k, icon: NAV_ICONS[k], label: routeLabel(k) })),
    }));

  const menuItems: MenuProps['items'] = [
    {
      key: 'g-personal',
      type: 'group',
      label: '个人',
      children: [
        { key: 'appearance', icon: <SkinOutlined />, label: '外观' },
        { key: 'account', icon: <UserOutlined />, label: '账户' },
      ],
    },
    ...(isAdmin
      ? [
          {
            key: 'g-platform',
            type: 'group' as const,
            label: '平台',
            children: [
              { key: 'model', icon: <ApiOutlined />, label: '模型' },
              { key: 'governance', icon: <SafetyCertificateOutlined />, label: '治理' },
              { key: 'notify', icon: <NotificationOutlined />, label: '通知' },
            ],
          },
        ]
      : []),
    ...assetGroupItems,
  ];

  return (
    <Form form={govForm} layout="vertical" requiredMark={false} component={false}>
      <div className="settings-shell">
        <div className="settings-menu">
          <Menu
            mode="inline"
            selectedKeys={[activeTab]}
            onClick={(e) => switchTab(e.key as SettingsTab)}
            items={menuItems}
            style={{ borderInlineEnd: 'none', background: 'transparent' }}
          />
        </div>
        <div className="settings-content">
          {AssetPane ? (
            /* 资产段（批次一百二十五）：全宽嵌入原视图——.page/flex 根在本壳内自适应，
               留白与内部滚动由各视图自带样式承担 */
            <div className="settings-embed">
              <AssetPane />
            </div>
          ) : (
          <div style={{ maxWidth: 860, margin: '0 auto', display: 'flex', flexDirection: 'column', gap: 16, paddingBottom: 24 }}>
            {activeTab === 'appearance' && <AppearancePane />}
            {activeTab === 'account' && <AccountPane />}

            {isAdmin && activeTab === 'model' && <LlmPane />}

            {isAdmin && activeTab === 'governance' && <GovernancePane gov={gov} saving={govSaving} onSave={saveGov} />}

            {isAdmin && activeTab === 'notify' && <NotifyPane saving={govSaving} onSave={saveGov} />}
          </div>
          )}
        </div>
      </div>
    </Form>
  );
}
