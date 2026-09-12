// OverviewView 组件测试（jsdom）：mock API 层，验证统计卡/资产栅格/待审批卡渲染与跳转语义。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';
import type { OverviewView as OverviewData } from '../../types/api';
import { OverviewView } from './OverviewView';

vi.mock('../../api/overview', () => ({
  getOverview: vi.fn(async () => fixt1),
}));

vi.mock('../../store/sessionStore', async (orig) => ({
  ...(await orig<typeof import('../../store/sessionStore')>()),
}));

import { getOverview } from '../../api/overview';

const fixt1: OverviewData = {
  sessions: { total: 12, active: 2, waiting_approval: 1, succeeded: 8, failed: 1, cancelled: 0, today: 3 },
  usage: { prompt_tokens: 900, completion_tokens: 100, llm_calls: 42, cost_usd: 0.53, sessions_7d: 9, since: '2026-09-06T00:00:00+08:00' },
  trend: Array.from({ length: 7 }, (_, i) => ({ date: `09-0${i + 7}`, sessions: i, tokens: i * 100, cost_usd: i * 0.1 })),
  assets: {
    experts_enabled: 20, experts_total: 20, skills: 6, mcp_enabled: 5, mcp_total: 5,
    credentials: 2, automations_active: 1, degraded: [],
  },
  approvals_pending: 2,
  recent_audit: [{ id: 1, type: 'approval_submitted', level: 'warn', payload: '{}', created_at: '2026-09-13T00:00:00+08:00' }],
  agent_dist: [{ key: 'specialists/io-analysis', n: 8 }, { key: 'compliance/change-control', n: 3 }],
};

describe('OverviewView', () => {
  beforeAll(() => {
    // antd 响应式栅格在 jsdom 无 matchMedia
    window.matchMedia = ((q: string) => ({
      matches: false, media: q, onchange: null,
      addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
      dispatchEvent() { return false; },
    })) as unknown as typeof window.matchMedia;
  });
  afterEach(() => cleanup());

  it('渲染统计卡与联动语义（待审批>0 可点击、成本/用量展示）', async () => {
    render(<OverviewView />);
    expect(await screen.findByText('累计会话')).toBeTruthy();
    expect(screen.getByText('点击进入审批中心')).toBeTruthy();
    expect(screen.getByText('7 日成本')).toBeTruthy();
    expect(screen.getByText('$0.53')).toBeTruthy();
    expect(screen.getByText('LLM 调用（7 日）')).toBeTruthy();
    expect(getOverview).toHaveBeenCalled();
  });

  it('渲染资产健康栅格与专家调用分布柱状卡', async () => {
    render(<OverviewView />);
    expect(await screen.findByText('资产健康')).toBeTruthy();
    expect(screen.getByText('专家 · 启用 20 / 20')).toBeTruthy();
    expect(screen.getByText('MCP · 启用 5 / 5')).toBeTruthy();
    expect(screen.getByText('专家调用分布（7 日）')).toBeTruthy();
    // 柱状图轴标签剥前缀
    expect(screen.getByText('io-analysis')).toBeTruthy();
  });

  it('degraded 非空时出现降级告警', async () => {
    const degraded = { ...fixt1, assets: { ...fixt1.assets, degraded: ['experts'] } };
    vi.mocked(getOverview).mockResolvedValueOnce(degraded);
    render(<OverviewView />);
    expect(await screen.findByText(/部分资产面聚合降级/)).toBeTruthy();
  });
});
