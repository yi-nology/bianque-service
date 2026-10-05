// OverviewView 组件测试（jsdom）：mock API 层，验证行动台布局——快速发起/待办卡/
// 资产栅格/系统状态紧凑条（mock+降级）渲染与跳转语义（spec 2026-09-19-console-workbench-simplify）。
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
import { useAuthStore } from '../../store/authStore';
import { useSessionStore } from '../../store/sessionStore';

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

  it('行动台：快速发起按钮 + 待办卡联动语义 + 成本卡', async () => {
    render(<OverviewView />);
    expect(await screen.findByText('发起诊断')).toBeTruthy();
    expect(screen.getByText('点击进入审批中心')).toBeTruthy();
    expect(screen.getByText('会话动态')).toBeTruthy();
    expect(screen.getByText('7 日成本')).toBeTruthy();
    expect(screen.getByText('$0.53')).toBeTruthy();
    expect(getOverview).toHaveBeenCalled();
  });

  it('渲染资产健康栅格与专家调用分布柱状卡', async () => {
    // 资产健康/审计面板是 admin 运营面（2026-09-29 权限面），admin 态才渲染
    useAuthStore.setState({ role: 'admin' });
    render(<OverviewView />);
    expect(await screen.findByText('资产健康')).toBeTruthy();
    expect(screen.getByText('专家 · 启用 20 / 20')).toBeTruthy();
    expect(screen.getByText('MCP · 启用 5 / 5')).toBeTruthy();
    expect(screen.getByText('专家调用分布（7 日）')).toBeTruthy();
    // 柱状图轴标签剥前缀
    expect(screen.getByText('io-analysis')).toBeTruthy();
  });

  it('最近会话行渲染相对时间（store 数据直落，批次一百五十二）', async () => {
    useSessionStore.setState({
      sessions: [
        {
          session_id: 's1', case_id: 'c1', status: 'succeeded', title: 'CPU 飙高排查', host: 'web-01',
          prompt_tokens: 0, completion_tokens: 0, llm_calls: 0, cost_usd: 0, updated_at: new Date().toISOString(),
        },
      ],
    });
    render(<OverviewView />);
    expect(await screen.findByText('CPU 飙高排查')).toBeTruthy();
    expect(screen.getByText('刚刚')).toBeTruthy();
  });

  it('非 admin 不渲染资产健康与审计面板（权限面收口）', async () => {
    useAuthStore.setState({ role: 'user' });
    render(<OverviewView />);
    expect(await screen.findByText('7 日成本')).toBeTruthy();
    expect(screen.queryByText('资产健康')).toBeNull();
    expect(screen.queryByText('系统活动（审计）')).toBeNull();
    // 属主面数据照常渲染
    expect(screen.getByText('专家调用分布（7 日）')).toBeTruthy();
  });

  it('一切正常时不渲染系统状态行', async () => {
    render(<OverviewView />);
    await screen.findByText('发起诊断');
    expect(screen.queryByText(/模拟模式/)).toBeNull();
    expect(screen.queryByText(/资产聚合降级/)).toBeNull();
  });

  it('mock 链路形态出现系统状态行（紧凑条替代横幅）', async () => {
    const mocked: OverviewData = { ...fixt1, llm: { mock: true, model: 'mock-model' } };
    vi.mocked(getOverview).mockResolvedValueOnce(mocked);
    render(<OverviewView />);
    expect(await screen.findByText(/模拟模式/)).toBeTruthy();
  });

  it('degraded 非空时出现降级系统状态', async () => {
    const degraded = { ...fixt1, assets: { ...fixt1.assets, degraded: ['experts'] } };
    vi.mocked(getOverview).mockResolvedValueOnce(degraded);
    render(<OverviewView />);
    expect(await screen.findByText(/资产聚合降级/)).toBeTruthy();
  });
});
