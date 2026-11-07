// OverviewView 组件测试（jsdom）：mock API 层与活动流 hook，验证行动台+洞察台布局——
// 快速发起/待办卡/成功率/时延/成本/趋势指标切换/失败归因/合议质量/实时活动/告警（admin）/
// 资产栅格/系统状态紧凑条渲染与跳转语义（批次一百五十二布局 + 一百五十八洞察面）。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import type { OverviewView as OverviewData } from '../../types/api';
import { OverviewView } from './OverviewView';

vi.mock('../../api/overview', () => ({
  getOverview: vi.fn(async () => fixt1),
}));

vi.mock('../../hooks/useOverviewActivity', () => ({
  useOverviewActivity: vi.fn(() => ({
    items: [
      { id: 3, session_id: 's1', type: 'session_finished', level: 'error', title: '磁盘水位告警会话', creator: 'u', created_at: new Date().toISOString() },
      { id: 2, session_id: 's2', type: 'approval_requested', level: 'info', title: '内存泄漏会话', creator: 'u', created_at: new Date().toISOString() },
    ],
    connected: true,
  })),
}));

vi.mock('../../store/sessionStore', async (orig) => ({
  ...(await orig<typeof import('../../store/sessionStore')>()),
}));

import { getOverview } from '../../api/overview';
import { ApiError } from '../../api/client';
import { useAuthStore } from '../../store/authStore';
import { useSessionStore } from '../../store/sessionStore';

const fixt1: OverviewData = {
  sessions: { total: 12, active: 2, waiting_approval: 1, succeeded: 8, failed: 1, cancelled: 0, today: 3 },
  sessions_ext: { completed: 9, success_rate: 88.9, success_rate_prev: 95 },
  usage: { prompt_tokens: 900, completion_tokens: 100, llm_calls: 42, cost_usd: 0.53, sessions_7d: 9, since: '2026-09-06T00:00:00+08:00' },
  usage_ext: { sessions_prev: 7, tokens_prev: 800, llm_calls_prev: 30, cost_usd_prev: 0.4, duration_min: 126 },
  trend: Array.from({ length: 7 }, (_, i) => ({ date: `09-0${i + 7}`, sessions: i, tokens: i * 100, cost_usd: i * 0.1 })),
  assets: {
    experts_enabled: 20, experts_total: 20, skills: 6, mcp_enabled: 5, mcp_total: 5,
    credentials: 2, automations_active: 1, degraded: [],
  },
  approvals_pending: 2,
  recent_audit: [{ id: 1, type: 'approval_submitted', level: 'warn', payload: '{}', created_at: '2026-09-13T00:00:00+08:00' }],
  agent_dist: [{ key: 'specialists/io-analysis', n: 8 }, { key: 'compliance/change-control', n: 3 }],
  llm: { mock: false, model: '' },
  window_days: 7,
  latency: { p50_ms: 120, p95_ms: 480, samples: 42 },
  quality: { total: 12, skipped: 1, conflicts: 2, conflict_rate: 16.7, high_confidence: 7 },
  route: {
    total: 18, general: 6, deterministic: 12, general_rate: 33.3,
    clarify: 2, arbitrated: 1, fallback: 3, no_track: 0,
    sources: [
      { source: 'llm', n: 8 },
      { source: 'keyword', n: 6 },
      { source: 'fallback', n: 3 },
      { source: 'disambig', n: 1 },
    ],
  },
  failures: {
    total: 3,
    buckets: [{ key: 'timeout', n: 2 }, { key: 'budget', n: 1 }],
    daily: Array.from({ length: 7 }, (_, i) => ({ date: `09-0${i + 7}`, failed: i === 6 ? 3 : 0 })),
  },
  alerts: {
    total: 5, critical: 1, warning: 3, info: 1,
    recent: [{ severity: 'critical', host: 'web-01', title: 'CPU 持续 100%', status: 'session_created', session_id: 's1', starts_at: '', created_at: new Date().toISOString() }],
  },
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
  afterEach(() => {
    cleanup();
    try {
      localStorage.clear();
    } catch {
      /* ignore */
    }
  });

  it('行动台：快速发起按钮 + 待办卡联动语义 + 成本卡（同环比徽标）', async () => {
    render(<OverviewView />);
    expect(await screen.findByText('对话')).toBeTruthy();
    expect(screen.getByText('点击进入审批中心')).toBeTruthy();
    expect(screen.getByText('会话动态')).toBeTruthy();
    expect(screen.getByText('7 日成本')).toBeTruthy();
    expect(screen.getByText('$0.53')).toBeTruthy();
    // 成本同环比：0.53 vs 0.40 = ↑32.5% → ≥10 取整 33%（降=好 → 红）
    expect(screen.getByText('↑33%')).toBeTruthy();
    expect(getOverview).toHaveBeenCalledWith(7);
  });

  it('洞察面：成功率/时延/失败归因/合议质量/实时活动/告警（admin）逐卡显形', async () => {
    useAuthStore.setState({ role: 'admin' });
    render(<OverviewView />);
    expect(await screen.findByText(/88\.9%/)).toBeTruthy(); // 窗口成功率（文本与同环比徽标同节点，正则匹配）
    expect(screen.getByText('p95 480 ms · 42 样本')).toBeTruthy();
    expect(screen.getByText('失败归因')).toBeTruthy();
    expect(screen.getByText('超时')).toBeTruthy();
    expect(screen.getByText('预算/配额')).toBeTruthy();
    expect(screen.getByText('合议质量')).toBeTruthy();
    expect(screen.getByText('冲突 2（16.7%）· 跳过 1 · 高置信 7')).toBeTruthy();
    expect(screen.getByText('实时活动')).toBeTruthy();
    expect(screen.getByText('告警动态（7 日）')).toBeTruthy();
    expect(screen.getByText('CPU 持续 100%')).toBeTruthy();
    // 路由观察卡（批次二百四十一 R3 看板）：轨道分布+纠偏信号+命中层显形
    expect(screen.getByText('路由观察')).toBeTruthy();
    expect(screen.getByText(/确定性轨 12/)).toBeTruthy();
    expect(screen.getByText(/通用轨 6（33\.3%）/)).toBeTruthy();
    expect(screen.getByText('纠偏信号：反问 2 · 仲裁翻案 1 · 词面兜底 3 / 共 18 轮')).toBeTruthy();
    expect(screen.getByText('兜底 3')).toBeTruthy();
  });

  it('未登录（401）→ 登录引导面，而不是把 401 文案当红字钉在主区（批次五百零五）', async () => {
    // 缺陷本体：匿名进总览只有一行红字「未登录或登录已过期，请重新登录」，
    // 其余 85% 全空（实弹截图在案）——观感像页面坏了。401 的处置面是全局登录框
    // （api/client 单一路径），页面本体应给引导面。
    vi.mocked(getOverview).mockRejectedValueOnce(new ApiError(401, '未登录或登录已过期，请重新登录'));
    render(<OverviewView />);
    expect(await screen.findByText('登录后查看平台运行态')).toBeTruthy();
    expect(screen.getByText('登录 / 注册')).toBeTruthy();
    // 反向：401 不得再走「加载失败」红字分支
    expect(screen.queryByText(/总览加载失败/)).toBeNull();
  });

  it('真错误（非 401）仍走「加载失败」文案', async () => {
    // 负对照：别把 isAuthError 做成「所有错误都当未登录」——500 必须还能看见原因
    vi.mocked(getOverview).mockRejectedValueOnce(new ApiError(500, '后端内部错误'));
    render(<OverviewView />);
    expect(await screen.findByText(/总览加载失败/)).toBeTruthy();
    expect(screen.queryByText('登录后查看平台运行态')).toBeNull();
  });

  it('窗口切换器：切 14 天后以 days=14 重拉（布局偏好持久化）', async () => {
    render(<OverviewView />);
    await screen.findByText('对话');
    fireEvent.click(screen.getByText('14 天'));
    await vi.waitFor(() => expect(getOverview).toHaveBeenCalledWith(14));
    expect(localStorage.getItem('bq.overview.days')).toBe('14');
  });

  it('趋势指标切换：失败档渲染（逐日失败曲线源失败归因）', async () => {
    render(<OverviewView />);
    await screen.findByText('对话');
    fireEvent.click(screen.getByText('失败'));
    // 切档后 localStorage 落痕即语义（曲线渲染由 LineChart 自身测试覆盖）
    expect(localStorage.getItem('bq.overview.trendMetric')).toBe('failed');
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

  it('资产健康子卡等高 + 说明文字贴底（批次四百四五十：大小不一致的修复）', async () => {
    // 卡体不撑满行高 ⇒ 高度随文案行数变化 ⇒ 五张子卡高低不齐（用户指画在案）。
    // ⇒ 判据钉住两个**结构契约**（jsdom 无布局 ⇒ 不能断言像素高度）：
    //   ① 每张子卡 Card 带 `height:100%`；
    //   ② body 是 flex 列且说明文字 `marginTop:auto`（贴底 ⇒ 数字同一线、说明同一底线）。
    useAuthStore.setState({ role: 'admin' });
    const { container } = render(<OverviewView />);
    await screen.findByText('资产健康');
    const cards = Array.from(container.querySelectorAll('.ant-card-bordered')) as HTMLElement[];
    // 资产健康区的 5 张子卡（外层「资产健康」卡不含 ant-card-bordered 子级）
    const sub = cards.filter((c) => c.querySelector('.ant-card-head-title') === null);
    expect(sub.length).toBeGreaterThanOrEqual(5);
    for (const c of sub) {
      expect(c.style.height).toBe('100%');
    }
    // 说明文字贴底：至少一张子卡的说明带 marginTop:auto
    const autos = Array.from(container.querySelectorAll('.ant-card-body .ant-typography[style*="margin-top"]'));
    expect(autos.length).toBeGreaterThan(0);
  });

  it('等高卡的根是纵向 flex + body 用 flex:1（防内容被裁）', async () => {
    // ⚠️ **body 不能用 `height:100%`**——Card 是 head+body 结构，body 占 100% 会连
    // head 一起超出卡体 ⇒ **内容被裁**（实弹：说明文字直接消失，而上面那条判据
    // 仍全绿——它只查 height 与 marginTop，查不出裁切）。
    // ⇒ 正确形态：Card **根**纵向 flex（走 `style`，因 antd Card 的语义插槽没有
    // `root`）+ body `flex:1`（占满 head 之外的剩余高度）。
    useAuthStore.setState({ role: 'admin' });
    const { container } = render(<OverviewView />);
    await screen.findByText('资产健康');
    const cards = Array.from(container.querySelectorAll('.ant-card-bordered')) as HTMLElement[];
    const sub = cards.filter((c) => c.querySelector('.ant-card-head-title') === null);
    for (const c of sub) {
      // 根：纵向 flex
      expect(c.style.display).toBe('flex');
      expect(c.style.flexDirection).toBe('column');
      // body：flex:1（不是 height:100%）
      const body = c.querySelector('.ant-card-body') as HTMLElement;
      expect(body).toBeTruthy();
      expect(body.style.flex).toBe('1 1 0%');
      expect(body.style.height).not.toBe('100%');
    }
  });

  it('等高行的 Row 必须 align=stretch（antd Col 是 display:block ⇒ 不 stretch）', async () => {
    // ⚠️ **这是「卡体 height:100% 却仍然不等高」的根因**（实弹 CDP 实测：
    // KPI 五卡 118 vs 161px）——antd 的 Col 是 `display:block`，**不随行高拉伸**
    // ⇒ Card 的 100% 没有参照物 ⇒ Row 必须显式 `align="stretch"`（缺省是 start）。
    // ⇒ 判据钉住 Row 的 align 属性（不钉住就会退化回「看起来差不多」的 start）。
    useAuthStore.setState({ role: 'admin' });
    const { container } = render(<OverviewView />);
    await screen.findByText('资产健康');
    const rows = Array.from(container.querySelectorAll('.ant-row')) as HTMLElement[];
    // 至少三行带等高卡（KPI 行 / 最近会话+趋势行 / 洞察行）都应 stretch
    const stretchRows = rows.filter((r) => r.className.includes('ant-row-stretch'));
    expect(stretchRows.length).toBeGreaterThanOrEqual(3);
  });

  it('最近会话行渲染相对时间（store 数据直落，批次一百五十二）', async () => {
    useSessionStore.setState({
      sessions: [
        {
          session_id: 's1', case_id: 'c1', status: 'succeeded', title: 'CPU 飙高排查', host: 'web-01',
          prompt_tokens: 0, completion_tokens: 0, llm_calls: 0, cost_usd: 0, updated_at: new Date().toISOString(),
          cluster: '', target_pending: false,
        },
      ],
    });
    render(<OverviewView />);
    expect(await screen.findByText('CPU 飙高排查')).toBeTruthy();
    expect(screen.getAllByText('刚刚').length).toBeGreaterThan(0); // 最近会话行 + 实时活动行均显示相对时间
  });

  it('非 admin 不渲染资产健康/审计/告警（权限面收口）', async () => {
    useAuthStore.setState({ role: 'user' });
    render(<OverviewView />);
    expect(await screen.findByText('7 日成本')).toBeTruthy();
    expect(screen.queryByText('资产健康')).toBeNull();
    expect(screen.queryByText('系统活动（审计）')).toBeNull();
    expect(screen.queryByText('告警动态（7 日）')).toBeNull();
    // 属主面数据照常渲染
    expect(screen.getByText('专家调用分布（7 日）')).toBeTruthy();
  });

  it('洞察面字段缺省（旧服务端/取数失败）卡隐藏不崩', async () => {
    const bare: OverviewData = {
      ...fixt1,
      latency: undefined, quality: undefined, failures: undefined, alerts: undefined, route: undefined,
    };
    vi.mocked(getOverview).mockResolvedValueOnce(bare);
    render(<OverviewView />);
    expect(await screen.findByText('对话')).toBeTruthy();
    expect(screen.queryByText('失败归因')).toBeNull();
    expect(screen.queryByText('合议质量')).toBeNull();
    expect(screen.queryByText('路由观察')).toBeNull(); // 批 241 观察卡随字段缺省隐藏
    // 时延卡常驻（零样本空态）
    expect(screen.getByText('窗口内无 LLM 调用')).toBeTruthy();
  });

  it('一切正常时不渲染系统状态行', async () => {
    render(<OverviewView />);
    await screen.findByText('对话');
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
