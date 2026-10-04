// 设置页（spec 2026-09-20-console-settings-page；批次一百零五重构为左 Tab 分层；
// 批次一百二十五收编侧栏平台/管理十二项为「能力/集成/管理」三段资产 Tab）：
// 个人段（外观/账户）全员可见，平台段（模型/治理/通知）仅管理员，资产段按
// visibleSettingsTabs 角色规则（匿名不可见 / 非 admin 隐 adminOnly 项）。导航入口固定在
// 侧栏底部齿轮（routes HIDDEN_NAV），tab 走 hash 深链（#/settings?tab=model）；旧资产
// 深链（#/experts 等）由 assetNavStore 翻译进对应资产 Tab。
// 语义：etc 文件配置为基座，本页保存写 DB 覆盖层（重启保持），保存即热生效——
// LLM 走模型链重建换装（fast 切片 / deep 深度思考 / judge 裁决三角色）；治理/通知组经
// 各执行侧 setter（审批逐单、编排逐 run、推送逐次读）。API Key 写-only，留空保持现有。
// 探测直打目标端点，不受 BQ_LLM_MOCK 影响。平台段数据按角色门控拉取（非 admin 不发
// 必然 403 的请求，后端 requireAdmin 兜底不变）。
import { App as AntApp, Alert, Button, Card, Col, Form, Input, InputNumber, Menu, Popconfirm, Row, Segmented, Select, Space, Switch, Tag, Tooltip, Typography } from 'antd';
import type { MenuProps } from 'antd';
import { ApiOutlined, NotificationOutlined, PlusOutlined, QuestionCircleOutlined, SafetyCertificateOutlined, SaveOutlined, SkinOutlined, UserOutlined } from '@ant-design/icons';
import type { ComponentType } from 'react';
import { useEffect, useState } from 'react';
import {
  getGovernanceSettings,
  getLLMSettings,
  testLLMSettings,
  updateGovernanceSettings,
  updateLLMSettings,
  type UpdateGovernancePayload,
  type UpdateProfilePayload,
} from '../../api/settings';
import { myTeams } from '../../api/teams';
import type { GovernanceSettings, LLMProbe, LLMRoles, LLMSettings } from '../../types/api';
import { errMsg } from '../../api/client';
import { useAuthStore } from '../../store/authStore';
import { useThemeStore } from '../../store/themeStore';
import type { ThemeMode } from '../../store/themeStore';
import { ModelPolicyCard } from './ModelPolicyCard';
import { routeLabel, ROUTES, SETTINGS_TAB_KEYS, subOf, visibleSettingsTabs } from '../../routes';
import type { AssetView } from '../../routes';
import { NAV_ICONS } from '../layout/navIcons';
import { ExpertsView } from '../experts/ExpertsView';
import { PluginsView } from '../plugins/PluginsView';
import { ChainsView } from '../chains/ChainsView';
import { ImView } from '../im/ImView';
import { WebhooksView } from '../admin/WebhooksView';
import { TicketsView } from '../admin/TicketsView';
import { MemoryView } from '../memory/MemoryView';
import { CredentialsView } from '../credentials/CredentialsView';
import { AccessLogsView } from '../admin/AccessLogsView';
import { InvitesView } from '../admin/InvitesView';
import { TeamsView } from '../admin/TeamsView';
import { EvalsView } from '../admin/EvalsView';

const FIELD_TIP = { color: 'var(--text-secondary)' };

const PLATFORM_FOOTNOTE =
  '保存值写入数据库覆盖层（重启保持）；字段清空/置 0=回落 etc/config 文件基座。进行中的编排与已创建的审批单按创建时的配置执行。';

// ── Tab 注册与 hash 深链（#/settings?tab=<key>；非法/缺省回落外观）──
// 批次一百二十五：资产段 Tab 键=routes 的 SETTINGS_TAB_KEYS（能力/集成/管理三段），
// 内容区全宽嵌入对应视图组件（ASSET_PANES）；基础五键保持原有 860px 表单列。
type BaseTab = 'appearance' | 'account' | 'model' | 'governance' | 'notify';
type SettingsTab = BaseTab | AssetView;

const PERSONAL_TABS: BaseTab[] = ['appearance', 'account'];
const ADMIN_TABS: BaseTab[] = ['model', 'governance', 'notify'];
const BASE_TABS: readonly string[] = [...PERSONAL_TABS, ...ADMIN_TABS, ...SETTINGS_TAB_KEYS];

// 资产段视图映射：键集=SETTINGS_TAB_KEYS，与 routes 注册表一一对应（批次一百二十五）。
const ASSET_PANES: Record<string, ComponentType> = {
  experts: ExpertsView,
  plugins: PluginsView,
  chains: ChainsView,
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

// ── 个人段：外观 ──
function AppearancePane() {
  const mode = useThemeStore((s) => s.mode);
  const setMode = useThemeStore((s) => s.setMode);
  return (
    <Card title="外观">
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        主题立即生效并记住偏好（跟随系统初始化，此后以本选择为准）；侧栏底部按钮为快捷切换。
      </Typography.Text>
      <div style={{ marginTop: 12 }}>
        <Segmented
          value={mode}
          onChange={(v) => setMode(v as ThemeMode)}
          options={[
            { value: 'dark' as ThemeMode, label: '🌙 暗黑' },
            { value: 'light' as ThemeMode, label: '☀️ 明亮' },
          ]}
        />
      </div>
    </Card>
  );
}

// ── 个人段：账户（当前身份 + 我的团队；首次给非 admin 用户团队可见性）──
function AccountPane() {
  const role = useAuthStore((s) => s.role);
  const identity = useAuthStore((s) => s.identity);
  const setLoginOpen = useAuthStore((s) => s.setLoginOpen);
  const [teams, setTeams] = useState<string[] | null>(null);

  useEffect(() => {
    if (role === 'anonymous') return;
    let alive = true;
    void myTeams()
      .then((r) => alive && setTeams(r.slugs ?? []))
      .catch(() => alive && setTeams([]));
    return () => {
      alive = false;
    };
  }, [role]);

  return (
    <Card title="账户">
      <Space direction="vertical" size={12} style={{ width: '100%' }}>
        <div>
          <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
            当前身份
          </Typography.Text>
          <Space size={8} style={{ marginTop: 4 }}>
            <Typography.Text strong style={{ fontSize: 14 }}>
              {identity}
            </Typography.Text>
            {role === 'admin' && <Tag color="gold">ADMIN</Tag>}
            {role === 'user' && <Tag>用户</Tag>}
          </Space>
        </div>
        {role === 'anonymous' ? (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            未登录：会话按浏览器匿名隔离且有每日额度限制。登录后不限次并可加入团队。
            <Button type="link" size="small" style={{ padding: 0 }} onClick={() => setLoginOpen(true)}>
              立即登录
            </Button>
          </Typography.Text>
        ) : (
          <div>
            <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
              我的团队
            </Typography.Text>
            <div style={{ marginTop: 4 }}>
              {teams === null ? (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  读取中…
                </Typography.Text>
              ) : teams.length === 0 ? (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  未加入任何团队（联系管理员添加成员）
                </Typography.Text>
              ) : (
                teams.map((t) => (
                  <Tag key={t} className="mono">
                    {t}
                  </Tag>
                ))
              )}
            </div>
            {role === 'admin' && (
              <Typography.Text type="secondary" style={{ fontSize: 11, display: 'block', marginTop: 8 }}>
                团队增删与成员管理在「设置 → 管理 → 团队」。
              </Typography.Text>
            )}
          </div>
        )}
      </Space>
    </Card>
  );
}

// 档案编辑行：提交载荷 + 掩码态 + 新建标记（新档桉名可填，既有档案名=ID 禁改）。
// 行 key 用模块级递增 _id 而非数组下标：可删行列表用 index 作 key 时，删中间行后
// 受控输入的 DOM 复用错位（中文输入法合成态/焦点串行）。
let nextRowSeq = 1;
const nextRowId = () => nextRowSeq++;

type ProfileRow = UpdateProfilePayload & { api_key_set: boolean; api_key_masked: string; isNew: boolean; _id: number };
type PriceRow = { name: string; input_per_m: number; output_per_m: number; _id: number };

function toProfileRow(p: {
  name: string; base_url: string; api_key_env: string; model: string; fallback_model: string;
  timeout_seconds: number; context_tokens: number; max_output_tokens: number;
  api_key_set: boolean; api_key_masked: string;
}): ProfileRow {
  return { ...p, api_key: '', isNew: false, _id: nextRowId() };
}

function emptyProfile(): ProfileRow {
  return {
    name: '', base_url: '', api_key_env: 'OPENAI_API_KEY', model: '', fallback_model: '',
    timeout_seconds: 0, context_tokens: 0, max_output_tokens: 0,
    api_key: '', api_key_set: false, api_key_masked: '', isNew: true, _id: nextRowId(),
  };
}

// 治理/通知提交载荷（数值 0/空串=回落文件基座）。
function toGovPayload(v: Record<string, any>): UpdateGovernancePayload {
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
  };
}

const RISK_OPTIONS = [
  { value: 1, label: 'L1 仅低危' },
  { value: 2, label: 'L2 低危+中危' },
  { value: 3, label: 'L3 中高危' },
  { value: 4, label: 'L4 全部（含高危删除）' },
];

const CHANNEL_OPTIONS = [
  { value: 'wecom', label: '企业微信' },
  { value: 'dingtalk', label: '钉钉' },
  { value: 'feishu', label: '飞书' },
  { value: 'raw', label: '原始文本' },
];

const ROLE_LABELS: { key: keyof LLMRoles; label: string; hint: string; extra: string }[] = [
  { key: 'fast', label: '快速模型（切片）', hint: '意图分诊/日常问答/报告聚合——高频低延迟，走轻量快档', extra: '必选：引擎全部分诊与聚合走该档' },
  { key: 'deep', label: '深度思考模型', hint: '诊疗方案/安全审计等治理敏感链（强链前缀）', extra: '留空=与快速模型同档不分档' },
  { key: 'judge', label: '裁决模型（结论合议）', hint: '多专家结论逐份仲裁+校准置信度', extra: '留空=回落快速模型' },
];

export function SettingsView() {
  const { message } = AntApp.useApp();
  const [form] = Form.useForm();
  const role = useAuthStore((s) => s.role);
  const isAdmin = role === 'admin';
  const [tab, setTab] = useState<SettingsTab>(readTab);
  const [llm, setLlm] = useState<LLMSettings | null>(null);
  const [rows, setRows] = useState<ProfileRow[]>([]);
  const [roles, setRoles] = useState<LLMRoles>({ fast: '', deep: '', judge: '' });
  const [gov, setGov] = useState<GovernanceSettings | null>(null);
  const [priceRows, setPriceRows] = useState<PriceRow[]>([]);
  const [saveBusy, setSaveBusy] = useState<'llm' | 'gov' | null>(null);
  const [testBusy, setTestBusy] = useState<number | null>(null); // 正在探测的档案下标
  const [probe, setProbe] = useState<{ idx: number; result: LLMProbe } | null>(null);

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
  const allowedTabs: readonly string[] = isAdmin
    ? BASE_TABS
    : [...PERSONAL_TABS, ...visibleSettingsTabs(role)];
  const activeTab: SettingsTab = allowedTabs.includes(tab) ? tab : 'appearance';
  // 资产段当前 Tab 对应的视图组件（基础五键为 undefined → 走 860px 表单列）。
  const AssetPane: ComponentType | undefined = ASSET_PANES[activeTab];

  const load = () => {
    void getLLMSettings()
      .then((s) => {
        setLlm(s);
        setRows(s.profiles.map(toProfileRow));
        setRoles(s.roles);
        setPriceRows(
          Object.entries(s.pricing ?? {}).map(([name, e]) => ({
            name, input_per_m: e.input_per_m, output_per_m: e.output_per_m, _id: nextRowId(),
          })),
        );
      })
      .catch((e) => message.error(errMsg(e, '读取模型设置失败')));
    void getGovernanceSettings()
      .then((g) => {
        setGov(g);
        form.setFieldsValue(g);
      })
      .catch((e) => message.error(errMsg(e, '读取治理设置失败')));
  };
  // 平台段数据按角色门控：非 admin 不发必然 403 的请求（bootstrap 异步恢复 admin 身份
  // 后本 effect 随 role 重跑补拉）。
  useEffect(() => {
    if (role !== 'admin') return;
    load();
  }, [role, form]); // eslint-disable-line react-hooks/exhaustive-deps

  const patchRow = (idx: number, patch: Partial<ProfileRow>) =>
    setRows((rs) => rs.map((r, i) => (i === idx ? { ...r, ...patch } : r)));

  const removeRow = (idx: number) => setRows((rs) => rs.filter((_, i) => i !== idx));

  const addRow = () => setRows((rs) => [...rs, emptyProfile()]);

  const saveLLM = () => {
    if (rows.length === 0) {
      message.error('至少保留一个模型档案');
      return;
    }
    if (rows.some((r) => !r.name.trim())) {
      message.error('存在未命名的模型档案');
      return;
    }
    if (!roles.fast || !rows.some((r) => r.name === roles.fast)) {
      message.error('请为「快速模型（切片）」选择有效档案');
      return;
    }
    setSaveBusy('llm');
    void updateLLMSettings({
      profiles: rows.map(({ api_key_set: _s, api_key_masked: _m, isNew: _n, ...p }) => p),
      roles,
      pricing: Object.fromEntries(priceRows.map((r) => [r.name, { input_per_m: r.input_per_m, output_per_m: r.output_per_m }])),
      pricing_set: true,
    })
      .then((r) => {
        setLlm(r.settings);
        setRows(r.settings.profiles.map(toProfileRow));
        setRoles(r.settings.roles);
        setPriceRows(
          Object.entries(r.settings.pricing ?? {}).map(([name, e]) => ({
            name, input_per_m: e.input_per_m, output_per_m: e.output_per_m, _id: nextRowId(),
          })),
        );
        setProbe(null);
        message.success(r.settings.mock ? '已保存（当前仍为 mock：缺 Key/模型或 BQ_LLM_MOCK=1）' : '已保存，模型链已按角色热切换');
      })
      .catch((e) => message.error(errMsg(e, '保存失败')))
      .finally(() => setSaveBusy(null));
  };

  const saveGov = () => {
    setSaveBusy('gov');
    void updateGovernanceSettings(toGovPayload(form.getFieldsValue()))
      .then((r) => {
        setGov(r.settings);
        form.setFieldsValue(r.settings);
        message.success('已保存并热生效');
      })
      .catch((e) => message.error(errMsg(e, '保存失败')))
      .finally(() => setSaveBusy(null));
  };

  // 每档案独立连通性探测（直打该档案端点；不经 mock 桩）。
  const testProfile = (idx: number) => {
    const r = rows[idx];
    setTestBusy(idx);
    setProbe(null);
    void testLLMSettings({
      base_url: r.base_url, model: r.model, api_key: r.api_key, timeout_seconds: r.timeout_seconds,
    })
      .then((result) => setProbe({ idx, result }))
      .catch((e) => setProbe({ idx, result: { ok: false, latency_ms: 0, error: errMsg(e, '探测请求失败') } }))
      .finally(() => setTestBusy(null));
  };

  const fastProfile = llm?.profiles.find((p) => p.name === llm.roles.fast) ?? llm?.profiles[0];
  const mockAlert = llm?.mock ? (
    <Alert
      type="warning"
      showIcon
      message="当前为 mock 模式"
      description={`引擎返回占位报告（${fastProfile?.api_key_set ? 'BQ_LLM_MOCK=1 强制' : '快速档未配置 API Key 或模型名'}）。为「快速模型」档案配置真实端点与 Key 后「保存并生效」即热切换为真实模型。`}
    />
  ) : (
    <Alert type="success" showIcon message="真实模型链运行中" description="配置修改保存后立即热生效，无需重启。" />
  );

  const roleOptions = rows.map((r) => ({ value: r.name, label: r.name }));

  // 治理/通知两个 Tab 共用同一 form 实例（Form component={false} 无 DOM 包裹）：
  // 未挂载 Tab 的字段值仍在 form store，任一 Tab 保存都是整份治理载荷（语义与单页版一致）。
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
    <Form form={form} layout="vertical" requiredMark={false} component={false}>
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

            {isAdmin && activeTab === 'model' && (
              <>
                {mockAlert}
                <Card
                  title="模型档案与角色分配"
                  extra={
                    <Button type="primary" icon={<SaveOutlined />} loading={saveBusy === 'llm'} onClick={saveLLM}>
                      保存并生效
                    </Button>
                  }
                >
                  {rows.map((row, idx) => (
                    <div
                      key={row._id}
                      style={{ border: '1px solid var(--border)', borderRadius: 10, padding: '12px 14px', marginBottom: 12 }}
                    >
                      <Space style={{ width: '100%', justifyContent: 'space-between', marginBottom: 8 }}>
                        <Space size={8}>
                          <Typography.Text strong>档案 {idx + 1}</Typography.Text>
                          {row.api_key_set && <Typography.Text type="secondary">密钥 {row.api_key_masked}</Typography.Text>}
                          {roles.fast === row.name && (
                            <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                              （快速模型）
                            </Typography.Text>
                          )}
                          {roles.deep === row.name && roles.deep !== roles.fast && (
                            <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                              （深度思考）
                            </Typography.Text>
                          )}
                          {roles.judge === row.name && roles.judge !== roles.fast && roles.judge !== roles.deep && (
                            <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                              （裁决）
                            </Typography.Text>
                          )}
                        </Space>
                        <Space size={4}>
                          <Button size="small" icon={<ApiOutlined />} loading={testBusy === idx} onClick={() => testProfile(idx)}>
                            测试
                          </Button>
                          {row.api_key_set && !row.revoke_key && (
                            <Popconfirm
                              title="吊销该档案的密封密钥？"
                              description="删除数据库密封行；该档案 Key 环境变量通道仍在。保存后生效。"
                              okText="吊销"
                              cancelText="取消"
                              onConfirm={() => patchRow(idx, { revoke_key: true })}
                            >
                              <Button danger size="small" type="text">
                                吊销密钥
                              </Button>
                            </Popconfirm>
                          )}
                          {row.revoke_key && (
                            <Typography.Text type="warning" style={{ fontSize: 11 }}>
                              将吊销（保存后生效）
                            </Typography.Text>
                          )}
                          {rows.length > 1 && (
                            <Button danger type="text" size="small" onClick={() => removeRow(idx)}>
                              删除档案
                            </Button>
                          )}
                        </Space>
                      </Space>
                      {probe?.idx === idx && (
                        <Alert
                          style={{ marginBottom: 10 }}
                          type={probe.result.ok ? 'success' : 'error'}
                          showIcon
                          message={probe.result.ok ? `连通正常（${probe.result.latency_ms}ms）` : `连通失败（${probe.result.latency_ms}ms）`}
                          description={probe.result.ok ? `模型回复：${probe.result.reply || '（空）'}` : probe.result.error}
                        />
                      )}
                      <Row gutter={12}>
                        <Col span={8}>
                          <Typography.Text type="secondary" style={{ fontSize: 12 }}>档案名（角色分配的引用名）</Typography.Text>
                          <Input
                            value={row.name}
                            placeholder="如 deepseek-main"
                            disabled={!row.isNew}
                            onChange={(e) => patchRow(idx, { name: e.target.value })}
                            style={{ marginTop: 4 }}
                          />
                        </Col>
                        <Col span={16}>
                          <Typography.Text type="secondary" style={{ fontSize: 12 }}>接口地址（OpenAI 兼容）</Typography.Text>
                          <Input
                            value={row.base_url}
                            placeholder="https://dashscope.aliyuncs.com/compatible-mode/v1"
                            onChange={(e) => patchRow(idx, { base_url: e.target.value })}
                            style={{ marginTop: 4 }}
                          />
                        </Col>
                      </Row>
                      <Row gutter={12} style={{ marginTop: 10 }}>
                        <Col span={12}>
                          <Typography.Text type="secondary" style={{ fontSize: 12 }}>模型名</Typography.Text>
                          <Input
                            value={row.model}
                            placeholder="如 qwen-plus / deepseek-r1"
                            onChange={(e) => patchRow(idx, { model: e.target.value })}
                            style={{ marginTop: 4 }}
                          />
                        </Col>
                        <Col span={12}>
                          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                            API Key（写-only）
                          </Typography.Text>
                          <Input.Password
                            value={row.api_key}
                            placeholder={row.api_key_set ? `••••••••${row.api_key_masked.replace('••••••••', '')}（留空保持）` : 'sk-...'}
                            autoComplete="new-password"
                            onChange={(e) => patchRow(idx, { api_key: e.target.value })}
                            style={{ marginTop: 4 }}
                          />
                        </Col>
                      </Row>
                      <Row gutter={12} style={{ marginTop: 10 }}>
                        <Col span={12}>
                          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                            <Space size={4}>
                              Key 环境变量名
                              <Tooltip title="部署侧主通道：该档案优先从该环境变量读 Key；设置页保存的 Key 存密封值，env 未设时生效。">
                                <QuestionCircleOutlined style={FIELD_TIP} />
                              </Tooltip>
                            </Space>
                          </Typography.Text>
                          <Input
                            value={row.api_key_env}
                            placeholder="OPENAI_API_KEY"
                            onChange={(e) => patchRow(idx, { api_key_env: e.target.value })}
                            style={{ marginTop: 4 }}
                          />
                        </Col>
                        <Col span={12}>
                          <Typography.Text type="secondary" style={{ fontSize: 12 }}>备份模型（同端点 failover，可空）</Typography.Text>
                          <Input
                            value={row.fallback_model}
                            placeholder="留空=不启用 failover"
                            onChange={(e) => patchRow(idx, { fallback_model: e.target.value })}
                            style={{ marginTop: 4 }}
                          />
                        </Col>
                      </Row>
                    </div>
                  ))}
                  <Button icon={<PlusOutlined />} onClick={addRow} style={{ marginBottom: 4 }}>
                    添加模型档案
                  </Button>

                  <div style={{ borderTop: '1px solid var(--border)', margin: '12px 0', paddingTop: 12 }}>
                    <Typography.Text strong>角色分配</Typography.Text>
                    {ROLE_LABELS.map((r) => (
                      <Row key={r.key} gutter={12} style={{ marginTop: 10 }} align="middle">
                        <Col span={9}>
                          <Space size={4}>
                            <Typography.Text style={{ fontSize: 13 }}>{r.label}</Typography.Text>
                            <Tooltip title={r.hint}>
                              <QuestionCircleOutlined style={FIELD_TIP} />
                            </Tooltip>
                          </Space>
                          <div>
                            <Typography.Text type="secondary" style={{ fontSize: 11 }}>{r.extra}</Typography.Text>
                          </div>
                        </Col>
                        <Col span={15}>
                          <Select
                            style={{ width: '100%' }}
                            placeholder="选择档案"
                            allowClear={r.key !== 'fast'}
                            value={roles[r.key] || undefined}
                            options={roleOptions}
                            onChange={(v) => setRoles((old) => ({ ...old, [r.key]: v ?? '' }))}
                          />
                        </Col>
                      </Row>
                    ))}
                  </div>
                </Card>

                <ModelPolicyCard />

                <Card
                  title="成本定价（USD / 1M tokens）"
                  extra={
                    <Button type="primary" icon={<SaveOutlined />} loading={saveBusy === 'llm'} onClick={saveLLM}>
                      保存并生效
                    </Button>
                  }
                >
                  <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginBottom: 10 }}>
                    键=模型名精确匹配（与档案模型名一致才计价）；未配价的调用成本记 0。清空全部行=回落文件基座定价。
                  </Typography.Text>
                  {priceRows.map((r, i) => (
                    <Row key={r._id} gutter={8} style={{ marginBottom: 8 }} align="middle">
                      <Col span={10}>
                        <Input
                          value={r.name}
                          placeholder="模型名（精确匹配）"
                          onChange={(e) =>
                            setPriceRows((rs) => rs.map((x, k) => (k === i ? { ...x, name: e.target.value } : x)))
                          }
                        />
                      </Col>
                      <Col span={6}>
                        <InputNumber
                          style={{ width: '100%' }}
                          min={0}
                          step={0.1}
                          value={r.input_per_m}
                          placeholder="输入价"
                          onChange={(v) => setPriceRows((rs) => rs.map((x, k) => (k === i ? { ...x, input_per_m: v ?? 0 } : x)))}
                        />
                      </Col>
                      <Col span={6}>
                        <InputNumber
                          style={{ width: '100%' }}
                          min={0}
                          step={0.1}
                          value={r.output_per_m}
                          placeholder="输出价"
                          onChange={(v) => setPriceRows((rs) => rs.map((x, k) => (k === i ? { ...x, output_per_m: v ?? 0 } : x)))}
                        />
                      </Col>
                      <Col span={2}>
                        <Button danger type="text" size="small" onClick={() => setPriceRows((rs) => rs.filter((_, k) => k !== i))}>
                          删
                        </Button>
                      </Col>
                    </Row>
                  ))}
                  <Button
                    size="small"
                    icon={<PlusOutlined />}
                    onClick={() => setPriceRows((rs) => [...rs, { name: '', input_per_m: 0, output_per_m: 0, _id: nextRowId() }])}
                  >
                    添加模型定价
                  </Button>
                </Card>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {PLATFORM_FOOTNOTE}
                </Typography.Text>
              </>
            )}

            {isAdmin && activeTab === 'governance' && (
              <>
                <Card
                  title="审批治理"
                  extra={
                    <Button type="primary" icon={<SaveOutlined />} loading={saveBusy === 'gov'} onClick={saveGov}>
                      保存并生效
                    </Button>
                  }
                >
                  <Row gutter={16}>
                    <Col span={12}>
                      <Form.Item
                        name="session_timeout_minutes"
                        label={
                          <Space size={4}>
                            会话墙钟上限（分钟）
                            <Tooltip title="单次编排任务总时长上限，到点强制 timed_out 收敛；0=关闭。保存后新会话即生效。">
                              <QuestionCircleOutlined style={FIELD_TIP} />
                            </Tooltip>
                          </Space>
                        }
                        extra="0=关闭"
                      >
                        <InputNumber min={0} max={10080} style={{ width: '100%' }} />
                      </Form.Item>
                    </Col>
                    <Col span={12}>
                      <Form.Item
                        name="step_timeout_seconds"
                        label={
                          <Space size={4}>
                            单环节上限（秒）
                            <Tooltip title="单环节 LLM 运行上限，到点环节强制失败；0=不限。">
                              <QuestionCircleOutlined style={FIELD_TIP} />
                            </Tooltip>
                          </Space>
                        }
                        extra="0=不限"
                      >
                        <InputNumber min={0} max={86400} style={{ width: '100%' }} />
                      </Form.Item>
                    </Col>
                  </Row>
                  <Form.Item name="approval_timeout_minutes" label="审批默认超时（分钟）" extra="超时未决策=自动拒绝（deny by default）；进行中单据不受影响">
                    <InputNumber min={1} max={1440} style={{ width: 200 }} />
                  </Form.Item>
                  <Form.Item
                    name="require_separate_approver"
                    label={
                      <Space size={8}>
                        审批人≠提审人
                        <Tooltip title="开启后人为会话的审批不得由发起人本人决策（防自提自批）；拒绝恒允许；L4 双确认不受影响。">
                          <QuestionCircleOutlined style={FIELD_TIP} />
                        </Tooltip>
                      </Space>
                    }
                    valuePropName="checked"
                    extra={gov?.require_separate_approver ? '当前：开启（人为会话强制分离）' : '当前：关闭（自提自批允许，默认）'}
                  >
                    <Switch />
                  </Form.Item>
                  <Form.Item
                    name="fast_track_enabled"
                    label={
                      <Space size={8}>
                        快速通道（低风险短超时档）
                        <Tooltip title="风险等级≤上限的审批单走更短超时档，加速低危变更；关闭时全部走默认超时。">
                          <QuestionCircleOutlined style={FIELD_TIP} />
                        </Tooltip>
                      </Space>
                    }
                    valuePropName="checked"
                  >
                    <Switch />
                  </Form.Item>
                  <Form.Item noStyle shouldUpdate={(a, b) => a.fast_track_enabled !== b.fast_track_enabled}>
                    {() =>
                      form.getFieldValue('fast_track_enabled') ? (
                        <Row gutter={16}>
                          <Col span={12}>
                            <Form.Item name="fast_track_timeout_minutes" label="快速档超时（分钟）" extra="0=默认 5 分钟">
                              <InputNumber min={0} max={1440} style={{ width: '100%' }} />
                            </Form.Item>
                          </Col>
                          <Col span={12}>
                            <Form.Item name="fast_track_max_risk" label="快速档最高风险等级" extra="低于等于该等级走快速档">
                              <Select options={RISK_OPTIONS} />
                            </Form.Item>
                          </Col>
                        </Row>
                      ) : null
                    }
                  </Form.Item>
                </Card>

                <Card
                  title="诊断链与结论合议"
                  extra={
                    <Button type="primary" icon={<SaveOutlined />} loading={saveBusy === 'gov'} onClick={saveGov}>
                      保存并生效
                    </Button>
                  }
                >
                  <Form.Item
                    name="chain_allow_execute"
                    label={
                      <Space size={8}>
                        链内执行节点总闸（allow_execute）
                        <Tooltip title="诊断链 v2 的 execute 节点实际执行命令的总开关。关闭时节点降级为留痕（不执行不阻塞）；生产环境缺省关。">
                          <QuestionCircleOutlined style={FIELD_TIP} />
                        </Tooltip>
                      </Space>
                    }
                    valuePropName="checked"
                    extra={gov?.chain_allow_execute ? '当前：开闸（链内命令真实执行）' : '当前：关闸（链内 execute 降级留痕，生产缺省）'}
                  >
                    <Switch />
                  </Form.Item>
                  <Form.Item
                    name="judge_enabled"
                    label={
                      <Space size={8}>
                        结论合议
                        <Tooltip title="多专家结论由合议 Agent 逐份裁决+校准置信度+综合总结（按流门控：fault_chain/pack_chain/patrol/healthcheck）。">
                          <QuestionCircleOutlined style={FIELD_TIP} />
                        </Tooltip>
                      </Space>
                    }
                    valuePropName="checked"
                  >
                    <Switch />
                  </Form.Item>
                </Card>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {PLATFORM_FOOTNOTE}
                </Typography.Text>
              </>
            )}

            {isAdmin && activeTab === 'notify' && (
              <>
                <Card
                  title="通知推送（IM 群机器人）"
                  extra={
                    <Button type="primary" icon={<SaveOutlined />} loading={saveBusy === 'gov'} onClick={saveGov}>
                      保存并生效
                    </Button>
                  }
                >
                  <Form.Item name="notify_url" label="Webhook 地址" extra="企微/钉钉/飞书群机器人 webhook；留空=不推送（其余配置仍保留）">
                    <Input.Password placeholder="https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=..." autoComplete="new-password" />
                  </Form.Item>
                  <Row gutter={16}>
                    <Col span={12}>
                      <Form.Item name="notify_channel" label="推送渠道">
                        <Select options={CHANNEL_OPTIONS} />
                      </Form.Item>
                    </Col>
                    <Col span={12}>
                      <Form.Item name="session_reports" label="会话终态报告卡" valuePropName="checked" extra="手工会话终态推报告到群">
                        <Switch />
                      </Form.Item>
                    </Col>
                  </Row>
                  <Form.Item name="notify_base_url" label="控制台外网前缀" extra="决策回链 <前缀>/console#approval=<id>；本机部署留空">
                    <Input placeholder="https://bianque.example.com" allowClear />
                  </Form.Item>
                </Card>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {PLATFORM_FOOTNOTE}
                </Typography.Text>
              </>
            )}
          </div>
          )}
        </div>
      </div>
    </Form>
  );
}
