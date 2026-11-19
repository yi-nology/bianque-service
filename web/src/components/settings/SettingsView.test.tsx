// SettingsView 组件测试（jsdom）：mock API 层，验证设置页布局——mock 模式警示条/
// 多模型档案与角色分配回填/密钥掩码态/治理与通知三卡（spec 2026-09-20-console-settings-page）。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import type { GovernanceSettingsView, LLMSettingsView } from '../../types/api';
import { useAuthStore } from '../../store/authStore';
import { SettingsView } from './SettingsView';

vi.mock('../../api/settings', async (orig) => {
  const actual = await orig<typeof import('../../api/settings')>();
  return {
    ...actual,
    getLLMSettings: vi.fn(async () => fixt1),
    updateLLMSettings: vi.fn(),
    testLLMSettings: vi.fn(),
    getGovernanceSettings: vi.fn(async () => fixtGov),
    updateGovernanceSettings: vi.fn(),
  };
});

vi.mock('../../api/usage', async (orig) => {
  const actual = await orig<typeof import('../../api/usage')>();
  return {
    ...actual,
    getModelPolicies: vi.fn(async () => ({ policies: { fast: [], deep: [], judge: [] } })),
    updateModelPolicies: vi.fn(),
  };
});

import { getLLMSettings } from '../../api/settings';

const fixt1: LLMSettingsView = {
  profiles: [
    {
      name: 'fast-main', base_url: 'https://token-plan-cn.xiaomimimo.com/v1', api_key_env: 'OPENAI_API_KEY',
      model: 'mimo-v2.5-pro', fallback_model: '', timeout_seconds: 0, context_tokens: 0, max_output_tokens: 0,
      api_key_set: false, api_key_masked: '', api_key_env_set: true, api_key_source: 'env',
    },
    {
      name: 'deep-r1', base_url: 'https://dashscope.example.com/compatible-mode/v1', api_key_env: 'DASHSCOPE_API_KEY',
      model: 'deepseek-r1', fallback_model: 'mimo-v2.5-pro', timeout_seconds: 300, context_tokens: 0, max_output_tokens: 0,
      api_key_set: true, api_key_masked: '••••••••ab2f', api_key_env_set: false, api_key_source: 'sealed',
    },
  ],
  roles: { fast: 'fast-main', deep: 'deep-r1', judge: 'fast-main' },
  pricing: { 'mimo-v2.5-pro': { input_per_m: 2, output_per_m: 8 } },
  mock: true,
  overridden: true,
};

const fixtGov: GovernanceSettingsView = {
  session_timeout_minutes: 240,
  step_timeout_seconds: 0,
  approval_timeout_minutes: 30,
  require_separate_approver: false,
  fast_track_enabled: true,
  fast_track_timeout_minutes: 5,
  fast_track_max_risk: 1,
  chain_allow_execute: false,
  judge_enabled: true,
  notify_url: '',
  notify_channel: 'wecom',
  notify_base_url: '',
  session_reports: true,
  semantic_enabled: true,
  semantic_min_score: 0.5,
  websearch_base_url: '',
  websearch_top_k: 5,
  overridden: true,
  // 三态（批次四百七十一）：只有被 DB 覆盖层钉住的字段以显式值回填表单，
  // 未覆盖字段走「跟随基座」态（null ⇒ 控件 placeholder 显示当前生效值）。
  // 「审批超时 30 分钟」以值可见 ⇒ 它必须是覆盖字段（真实前提，非假想）。
  overridden_fields: ['approval_timeout_minutes'],
};

describe('SettingsView', () => {
  beforeAll(() => {
    window.matchMedia = ((q: string) => ({
      matches: false, media: q, onchange: null,
      addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
      dispatchEvent() { return false; },
    })) as unknown as typeof window.matchMedia;
  });
  afterEach(() => {
    cleanup();
    window.location.hash = '';
    useAuthStore.setState({ role: 'anonymous', identity: 'anon' });
  });

  // 批次一百零五设置 Tab 分层后的渲染前提：平台段（模型/治理/通知）需要 admin 角色
  // + hash 深链——readTab 以 hash 为初值，非 admin 深链会被钳回外观页（此前 4 用例
  // 未跟随该重构，断言的元素根本不在默认外观页 DOM 里，2026-10-04 修复）。
  const renderSettings = (tab: string) => {
    window.location.hash = `#/settings?tab=${tab}`;
    useAuthStore.setState({ role: 'admin', identity: 'tester' });
    render(<SettingsView />);
  };

  it('mock 警示条 + 双档案回填（模型名/掩码态）', async () => {
    renderSettings('model');
    expect(await screen.findByText('当前为 mock 模式')).toBeTruthy();
    // fast 的 model 与 deep 的 fallback_model 同值 → 全部出现（≥2 处）
    expect((await screen.findAllByDisplayValue('mimo-v2.5-pro')).length).toBeGreaterThanOrEqual(2);
    expect(await screen.findByDisplayValue('deepseek-r1')).toBeTruthy();
    // 已配密钥的档案展示掩码态 placeholder
    expect(await screen.findByPlaceholderText(/••••••••ab2f（留空保持）/)).toBeTruthy();
    expect(getLLMSettings).toHaveBeenCalled();
  });

  it('角色分配三行：快速/深度思考/裁决', async () => {
    renderSettings('model');
    // 快速模型（切片）在角色分配行与模型策略卡两处合法出现 → 多匹配断言
    expect((await screen.findAllByText('快速模型（切片）')).length).toBeGreaterThanOrEqual(2);
    expect(await screen.findByText('深度思考模型')).toBeTruthy();
    expect(await screen.findByText('裁决模型（结论合议）')).toBeTruthy();
  });

  it('治理卡：三态回填（覆盖=显式值 / 未覆盖=跟随基座）+ 开关态文案', async () => {
    renderSettings('governance');
    expect(await screen.findByText('审批治理')).toBeTruthy();
    expect(await screen.findByText('工作流与结论合议')).toBeTruthy();
    // 开关态文案由生效值驱动（关闸=生产缺省）
    expect(await screen.findByText(/当前生效：关闸（链内 execute 降级留痕，生产缺省）/)).toBeTruthy();
    // 覆盖字段以显式值回填（fixture: approval_timeout_minutes 在 overridden_fields）
    expect(await screen.findByDisplayValue(30)).toBeTruthy(); // 审批超时 30 分钟
    // 未覆盖字段不回填值，走跟随基座态：placeholder 显示当前生效值（会话墙钟基座 240）
    expect(await screen.findByPlaceholderText(/跟随基座（当前生效 240）/)).toBeTruthy();
  });

  it('通知卡：IM 群机器人推送面', async () => {
    renderSettings('notify');
    expect(await screen.findByText('通知推送（IM 群机器人）')).toBeTruthy();
  });

  it('真实模式：运行中提示条', async () => {
    const real: LLMSettingsView = { ...fixt1, mock: false };
    const { getLLMSettings: mockGet } = await import('../../api/settings');
    (mockGet as ReturnType<typeof vi.fn>).mockResolvedValueOnce(real);
    renderSettings('model');
    expect(await screen.findByText('真实模型链运行中')).toBeTruthy();
  });

  // 批次三百二十二 env 遮蔽显性化：env 供钥档案必须自曝来源；键入新密钥时给出
  // 「保存将被拒绝」的事前警示（生产实弹：静默遮蔽导致换 key 自救全程无效）。
  it('env 遮蔽显性化：供钥来源标注 + 输入新密钥时拒绝警示', async () => {
    renderSettings('model');
    expect(await screen.findByText(/环境变量 OPENAI_API_KEY 供钥中/)).toBeTruthy();
    // fast-main 无密封值 → 密钥输入框 placeholder 为 sk-...（deep-r1 是掩码态）
    const keyInput = await screen.findByPlaceholderText('sk-...');
    fireEvent.change(keyInput, { target: { value: 'sk-freshly-typed' } });
    expect(await screen.findByText(/本次保存将被拒绝/)).toBeTruthy();
    expect(await screen.findByText(/清空「Key 环境变量名」/)).toBeTruthy();
  });

  // 探测结果标注「测的是哪把钥匙」：输入框明文=submitted（未保存的新钥匙），
  // 与生效钥匙（env/密封）区分——消除「测试过了保存没生效」割裂。
  it('探测结果标注所用密钥来源', async () => {
    const { testLLMSettings: mockTest } = await import('../../api/settings');
    (mockTest as ReturnType<typeof vi.fn>).mockResolvedValueOnce({
      ok: true, latency_ms: 42, reply: '正常', error: '', key_source: 'submitted',
    });
    renderSettings('model');
    const testBtns = await screen.findAllByText('测试');
    fireEvent.click(testBtns[0].closest('button')!);
    expect(await screen.findByText(/输入框新密钥（尚未保存）/)).toBeTruthy();
  });

  // 批次六百一十五：治理/通知此前每张卡挂一个「保存并生效」（三/两个按钮提交同一份
  // 载荷）⇒ 收成一条粘性保存条。判据：干净态文案、编辑后脏态文案、放弃修改还原值。
  it('治理保存条：脏态提示 + 放弃修改还原', async () => {
    renderSettings('governance');
    expect(await screen.findByText('当前无改动')).toBeTruthy();
    const url = await screen.findByPlaceholderText('http://searxng.internal:8888');
    fireEvent.change(url, { target: { value: 'http://searxng.local:8888' } });
    expect(await screen.findByText('有未保存的修改')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '放弃修改' }));
    expect((url as HTMLInputElement).value).toBe('');
    expect(await screen.findByText('当前无改动')).toBeTruthy();
  });

  it('通知页共用同一保存条', async () => {
    renderSettings('notify');
    expect(await screen.findByText('通知推送（IM 群机器人）')).toBeTruthy();
    expect(await screen.findByText('当前无改动')).toBeTruthy();
  });

  it('外观页不渲染治理保存条（个人段无平台载荷）', async () => {
    renderSettings('appearance');
    expect(await screen.findByText('主题模式')).toBeTruthy();
    expect(screen.queryByText(/当前无改动|有未保存的修改/)).toBeNull();
  });

  // 批次六百一十五：外观页模式选择从 Segmented 文字段改为两张预览卡（名称仍可见）。
  it('外观页：模式预览卡与色板名称可见', async () => {
    renderSettings('appearance');
    expect(await screen.findByRole('button', { name: /明亮/ })).toBeTruthy();
    expect(screen.getByRole('button', { name: /暗黑/ })).toBeTruthy();
    // 色板名称直接可读（旧实现只藏在 Tooltip）
    expect(screen.getByText('石板灰')).toBeTruthy();
    expect(screen.getByText('预览')).toBeTruthy();
  });

  // 批次六百一十五：账户页此前只有身份/团队两块裸文本，改密入口只藏在侧栏菜单里。
  it('账户页：身份/角色 + 改密入口 + 团队管理直达', async () => {
    renderSettings('account');
    expect(await screen.findByText('身份与安全')).toBeTruthy();
    expect(await screen.findByRole('button', { name: /修改口令/ })).toBeTruthy();
    expect(await screen.findByRole('button', { name: '团队管理' })).toBeTruthy();
  });
});
