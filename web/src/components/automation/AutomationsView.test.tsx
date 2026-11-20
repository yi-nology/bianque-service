// 定时任务卡片列表（批610）：四态 Segmented 计数（status 单源）、卡片调度摘要/失败留痕、
// 操作收敛进更多 Dropdown、Run now 模块级 Set 防连点、编辑态切 AutomationEditView。
// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntApp } from 'antd';

// store 桩：selector 形态直通可变状态（workflowsStore 本组件只读 + refreshAll/loadAll 动作）。
const storeState: {
  automations: unknown[];
  chains: unknown[];
  loading: boolean;
  loaded: boolean;
  loadAll: ReturnType<typeof vi.fn>;
  refreshAll: ReturnType<typeof vi.fn>;
} = {
  automations: [],
  chains: [],
  loading: false,
  loaded: true,
  loadAll: vi.fn(),
  refreshAll: vi.fn(),
};
vi.mock('../../store/workflowsStore', () => ({
  useWorkflowsStore: (sel: (s: typeof storeState) => unknown) => sel(storeState),
}));

vi.mock('../../api/automations', () => ({
  triggerAutomation: vi.fn(),
  setAutomationEnabled: vi.fn(),
  deleteAutomation: vi.fn(),
  // 批618：空态模板点击会切进 AutomationEditView——它消费的导出也要在 mock 面里
  previewCron: vi.fn().mockResolvedValue({ times: [] }),
  createAutomation: vi.fn(),
  updateAutomation: vi.fn(),
  nlDraftAutomation: vi.fn(),
}));
vi.mock('../../api/credentials', () => ({
  listCredentials: vi.fn().mockResolvedValue({ credentials: [] }),
}));
vi.mock('../../hooks/useExpertNames', () => ({
  useExpertOptions: () => ({ experts: [], bySlug: {} }),
}));
vi.mock('../../hooks/useTeamInfos', () => ({
  useTeamInfos: () => [],
  toTeamOptions: () => [],
}));

import * as autoApi from '../../api/automations';
import { AutomationsView } from './AutomationsView';

const auto = (over: Record<string, unknown>) =>
  ({
    id: 'a1', title: '规则', input: '', enabled: true, trigger_type: 'cron', cron_expr: '0 9 * * *',
    run_at: '', entry: 'patrol', host: '', overlap: 'skip', max_runs: 0, run_count: 3,
    status: 'active', next_run_at: '2026-11-20T09:00:00+08:00', last_run_at: '', last_session_id: '',
    created_by: 'u', created_at: '', updated_at: '', expert_slug: '', policy_mode: 'confirm',
    cluster: '', team_id: '', schedule_rule: undefined, last_error: '',
    ...over,
  }) as never;

beforeEach(() => {
  window.matchMedia = ((q: string) => ({
    matches: false, media: q, onchange: null,
    addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
    dispatchEvent() { return false; },
  })) as unknown as typeof window.matchMedia;
  vi.clearAllMocks();
  storeState.automations = [];
  storeState.loaded = true;
  window.location.hash = '#/workflows?tab=schedules';
});

afterEach(() => cleanup());

describe('AutomationsView 卡片列表（批610）', () => {
  it('四态胶囊按 status 计数并过滤卡片', () => {
    storeState.automations = [
      auto({ id: 'a1', status: 'active', title: '运行中规则' }),
      auto({ id: 'a2', status: 'failed', title: '失败规则', last_error: '上次触发编排失败', cron_expr: 'bad', run_count: 0 }),
      auto({ id: 'a3', status: 'completed', title: '完结规则', next_run_at: '' }),
    ];
    render(<AntApp><AutomationsView /></AntApp>);
    expect(screen.getByText('全部 3')).toBeTruthy();
    expect(screen.getByText('运行中 1')).toBeTruthy();
    expect(screen.getByText('已暂停 0')).toBeTruthy();
    expect(screen.getByText('已完结 1')).toBeTruthy();
    expect(screen.getByText('失败 1')).toBeTruthy();
    expect(screen.getByText('运行中规则')).toBeTruthy();
    expect(screen.getByText('失败规则')).toBeTruthy();
    // 失败留痕显形（批608 last_error 不静默）
    expect(screen.getByText('上次触发编排失败')).toBeTruthy();
    // 四态色：active 绿/失败红
    fireEvent.click(screen.getByText('失败 1'));
    expect(screen.getByText('失败规则')).toBeTruthy();
    expect(screen.queryByText('运行中规则')).toBeNull();
  });

  it('调度摘要优先 schedule_rule（每 61 分钟），cron-only 走 describeCron，一次性显时刻', () => {
    storeState.automations = [
      auto({ id: 'a1', title: '分钟规则', schedule_rule: { unit: 'minute', interval: 61, hour: 0, minute: 0, anchor_at: 1, weekdays: [], month_days: [], months: [], monthly_mode: '' } }),
      auto({ id: 'a2', title: 'cron 规则' }),
      auto({ id: 'a3', title: '一次性规则', trigger_type: 'run_at', run_at: '2026-11-21T08:00:00+08:00', cron_expr: '' }),
    ];
    render(<AntApp><AutomationsView /></AntApp>);
    expect(screen.getByText('每 61 分钟')).toBeTruthy();
    expect(screen.getByText('每天 09:00')).toBeTruthy();
    expect(screen.getByText('一次性 @ 2026-11-21 08:00')).toBeTruthy();
  });

  it('Run now 防连点：在途期二次点击不重复请求；成功后 refreshAll', async () => {
    storeState.automations = [auto({ id: 'a1' })];
    let resolveTrigger!: (v: unknown) => void;
    vi.mocked(autoApi.triggerAutomation).mockImplementation(
      () => new Promise((res) => { resolveTrigger = res; }) as never,
    );
    render(<AntApp><AutomationsView /></AntApp>);
    const runBtn = screen.getByLabelText('立即运行');
    fireEvent.click(runBtn);
    fireEvent.click(runBtn); // 在途：模块级 Set 拦截
    expect(autoApi.triggerAutomation).toHaveBeenCalledTimes(1);
    resolveTrigger({ session_id: 's1', case_id: 'c1' });
    await waitFor(() => expect(storeState.refreshAll).toHaveBeenCalled());
  });

  it('更多 Dropdown 收敛操作：暂停走 SetEnabled(false)（确认弹窗）', async () => {
    storeState.automations = [auto({ id: 'a1' })];
    vi.mocked(autoApi.setAutomationEnabled).mockResolvedValue({} as never);
    render(<AntApp><AutomationsView /></AntApp>);
    fireEvent.click(screen.getByLabelText('更多操作'));
    fireEvent.click(await screen.findByText('暂停'));
    // 确认弹窗（antd Modal 挂到 body）：取弹窗内主按钮（项目既有形态，同 KnowledgeGovernance）。
    await waitFor(() => expect(document.querySelectorAll('.ant-modal-confirm .ant-btn-primary').length).toBeGreaterThan(0));
    fireEvent.click(document.querySelector('.ant-modal-confirm .ant-btn-primary') as HTMLElement);
    await waitFor(() => expect(autoApi.setAutomationEnabled).toHaveBeenCalledWith('a1', false));
  });

  it('completed 规则的恢复项禁用（复制重建提示在后端 409 文案）', async () => {
    storeState.automations = [auto({ id: 'a3', status: 'completed', title: '完结规则', next_run_at: '' })];
    render(<AntApp><AutomationsView /></AntApp>);
    fireEvent.click(screen.getByLabelText('更多操作'));
    const resume = (await screen.findByText('恢复')).closest('[class*="menu-item"],li') as HTMLElement;
    expect(resume?.className).toContain('disabled');
  });

  it('mount 未 loaded 触发 loadAll；点编辑切编辑视图（hash edit 参）', () => {
    storeState.loaded = false;
    storeState.automations = [auto({ id: 'a1' })];
    render(<AntApp><AutomationsView /></AntApp>);
    expect(storeState.loadAll).toHaveBeenCalled();
    fireEvent.click(screen.getByLabelText('更多操作'));
    // Dropdown 为懒挂载，等菜单出现再点
    return screen.findByText('编辑').then((editItem) => {
      fireEvent.click(editItem);
      expect(window.location.hash).toBe('#/workflows?tab=schedules&edit=a1');
    });
  });
});

// 批618：空态模板目录——空列表时给 4 张场景模板卡；点卡=预填进编辑页（草稿读后即清，
// 因此断言编辑页表单已预填，而不是草稿还在 store 里）。
describe('AutomationsView 批618 模板目录', () => {
  it('空态显示模板卡，点击后编辑页按模板预填', async () => {
    window.location.hash = '#/workflows?tab=schedules';
    render(<AntApp><AutomationsView /></AntApp>);
    const cards = screen.getAllByTestId('automation-template');
    expect(cards.length).toBeGreaterThanOrEqual(4);
    expect(screen.getByText('每日全量巡检')).toBeTruthy();
    // 工作日模板的 cron 已被 describeCron 人话化（批618 扩展）
    expect(screen.getByText('工作日 18:00')).toBeTruthy();
    fireEvent.click(screen.getByText('每日全量巡检'));
    // 切进编辑页并预填（草稿被 AutomationEditView 消费）
    await waitFor(() => expect(screen.getByDisplayValue('每日全量巡检')).toBeTruthy());
  });
});

// 批620：非空列表「从模板新建」下拉——点模板项直接进编辑页预填（与空态卡片同一草稿面）。
describe('AutomationsView 批620 模板下拉', () => {
  it('从模板新建：点菜单项进入编辑页并按模板预填', async () => {
    storeState.automations = [auto({ id: 'a1' })];
    render(<AntApp><AutomationsView /></AntApp>);
    fireEvent.click(screen.getByText('从模板新建'));
    fireEvent.click(await screen.findByText('每周容量报告'));
    await waitFor(() => expect(screen.getByDisplayValue('每周容量报告')).toBeTruthy());
  });
});
