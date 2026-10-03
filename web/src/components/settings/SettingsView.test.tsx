// SettingsView 组件测试（jsdom）：mock API 层，验证设置页布局——mock 模式警示条/
// 多模型档案与角色分配回填/密钥掩码态/治理与通知三卡（spec 2026-09-20-console-settings-page）。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';
import type { GovernanceSettings, LLMSettings } from '../../types/api';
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

const fixt1: LLMSettings = {
  profiles: [
    {
      name: 'fast-main', base_url: 'https://token-plan-cn.xiaomimimo.com/v1', api_key_env: 'OPENAI_API_KEY',
      model: 'mimo-v2.5-pro', fallback_model: '', timeout_seconds: 0, context_tokens: 0, max_output_tokens: 0,
      api_key_set: false, api_key_masked: '',
    },
    {
      name: 'deep-r1', base_url: 'https://dashscope.example.com/compatible-mode/v1', api_key_env: 'DASHSCOPE_API_KEY',
      model: 'deepseek-r1', fallback_model: 'mimo-v2.5-pro', timeout_seconds: 300, context_tokens: 0, max_output_tokens: 0,
      api_key_set: true, api_key_masked: '••••••••ab2f',
    },
  ],
  roles: { fast: 'fast-main', deep: 'deep-r1', judge: 'fast-main' },
  pricing: { 'mimo-v2.5-pro': { input_per_m: 2, output_per_m: 8 } },
  mock: true,
  overridden: true,
};

const fixtGov: GovernanceSettings = {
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
  overridden: false,
};

describe('SettingsView', () => {
  beforeAll(() => {
    window.matchMedia = ((q: string) => ({
      matches: false, media: q, onchange: null,
      addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
      dispatchEvent() { return false; },
    })) as unknown as typeof window.matchMedia;
  });
  afterEach(() => cleanup());

  it('mock 警示条 + 双档案回填（模型名/掩码态）', async () => {
    render(<SettingsView />);
    expect(await screen.findByText('当前为 mock 模式')).toBeTruthy();
    // fast 的 model 与 deep 的 fallback_model 同值 → 全部出现（≥2 处）
    expect((await screen.findAllByDisplayValue('mimo-v2.5-pro')).length).toBeGreaterThanOrEqual(2);
    expect(await screen.findByDisplayValue('deepseek-r1')).toBeTruthy();
    // 已配密钥的档案展示掩码态 placeholder
    expect(await screen.findByPlaceholderText(/••••••••ab2f（留空保持）/)).toBeTruthy();
    expect(getLLMSettings).toHaveBeenCalled();
  });

  it('角色分配三行：快速/深度思考/裁决', async () => {
    render(<SettingsView />);
    // 快速模型（切片）在角色分配行与模型策略卡两处合法出现 → 多匹配断言
    expect((await screen.findAllByText('快速模型（切片）')).length).toBeGreaterThanOrEqual(2);
    expect(await screen.findByText('深度思考模型')).toBeTruthy();
    expect(await screen.findByText('裁决模型（结论合议）')).toBeTruthy();
  });

  it('治理与通知三卡：回填生效值 + 开关态文案', async () => {
    render(<SettingsView />);
    expect(await screen.findByText('审批治理')).toBeTruthy();
    expect(await screen.findByText('诊断链与结论合议')).toBeTruthy();
    expect(await screen.findByText('通知推送（IM 群机器人）')).toBeTruthy();
    // 开关态文案由生效值驱动（关闸=生产缺省）
    expect(await screen.findByText(/当前：关闸（链内 execute 降级留痕，生产缺省）/)).toBeTruthy();
    expect(await screen.findByDisplayValue(30)).toBeTruthy(); // 审批超时 30 分钟
  });

  it('真实模式：运行中提示条', async () => {
    const real: LLMSettings = { ...fixt1, mock: false };
    const { getLLMSettings: mockGet } = await import('../../api/settings');
    (mockGet as ReturnType<typeof vi.fn>).mockResolvedValueOnce(real);
    render(<SettingsView />);
    expect(await screen.findByText('真实模型链运行中')).toBeTruthy();
  });
});
