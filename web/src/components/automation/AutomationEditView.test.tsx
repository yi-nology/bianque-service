// 定时任务编辑页（批610）：Settings/History 双 tab、schedule builder 回填与人话摘要、
// History tab 运行 outcome 胶囊、返回 dirty 确认。store/api 全桩，视图行为冒烟。
// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntApp } from 'antd';

const storeState: {
  automations: unknown[];
  chains: unknown[];
  loaded: boolean;
  refreshAll: ReturnType<typeof vi.fn>;
  loadRuns: ReturnType<typeof vi.fn>;
} = {
  automations: [],
  chains: [],
  loaded: true,
  refreshAll: vi.fn(),
  loadRuns: vi.fn(),
};
vi.mock('../../store/workflowsStore', () => ({
  useWorkflowsStore: (sel: (s: typeof storeState) => unknown) => sel(storeState),
}));
vi.mock('../../api/automations', () => ({
  nlDraftAutomation: vi.fn(),
  previewCron: vi.fn().mockResolvedValue({ times: [] }),
  createAutomation: vi.fn(),
  updateAutomation: vi.fn(),
  setAutomationEnabled: vi.fn().mockResolvedValue({}),
  deleteAutomation: vi.fn().mockResolvedValue({}),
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
vi.mock('../../store/authStore', () => ({
  useAuthStore: (sel: (s: { role: string }) => unknown) => sel({ role: 'admin' }),
}));

import { AutomationEditView } from './AutomationEditView';

const auto = (over: Record<string, unknown>) =>
  ({
    id: 'a1', title: '每天巡检', input: '执行全量巡检', enabled: true, trigger_type: 'cron',
    cron_expr: '', run_at: '', entry: 'patrol', host: '', overlap: 'skip', max_runs: 0, run_count: 2,
    status: 'active', next_run_at: '2026-11-20T09:00:00+08:00', last_run_at: '', last_session_id: '',
    created_by: 'u', created_at: '', updated_at: '', expert_slug: '', policy_mode: 'confirm',
    cluster: '', team_id: '',
    schedule_rule: { unit: 'minute', interval: 61, hour: 0, minute: 0, anchor_at: 1, weekdays: [], month_days: [], months: [], monthly_mode: '' },
    last_error: '',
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
  storeState.chains = [];
  window.location.hash = '#/workflows?tab=schedules';
});

afterEach(() => cleanup());

describe('AutomationEditView（批610）', () => {
  it('新建态：NL 入口显形 + builder 默认「每天 09:00」摘要；History tab 禁用', () => {
    render(<AntApp><AutomationEditView editingId={null} onExit={() => undefined} /></AntApp>);
    expect(screen.getByText('用一句话创建')).toBeTruthy();
    expect(screen.getByText('每天 09:00')).toBeTruthy();
    expect((screen.getByText('运行历史').closest('.ant-tabs-tab') as HTMLElement).className).toContain('ant-tabs-tab-disabled');
  });

  it('编辑态回填 schedule_rule → builder 摘要「每 61 分钟」，NL 入口不显形', () => {
    storeState.automations = [auto({})];
    render(<AntApp><AutomationEditView editingId="a1" onExit={() => undefined} /></AntApp>);
    expect(screen.getByDisplayValue('每天巡检')).toBeTruthy();
    expect(screen.getByText('每 61 分钟')).toBeTruthy();
    expect(screen.queryByText('用一句话创建')).toBeNull();
  });

  it('编辑态 cron-only 回填 → cron 态显示表达式；一次性回填 → DatePicker 值', () => {
    storeState.automations = [
      auto({ id: 'a1', title: 'cron 规则', schedule_rule: undefined, cron_expr: '0 18 * * *' }),
    ];
    const { unmount } = render(<AntApp><AutomationEditView editingId="a1" onExit={() => undefined} /></AntApp>);
    expect(screen.getByDisplayValue('0 18 * * *')).toBeTruthy();
    unmount();
    storeState.automations = [
      auto({ id: 'a1', title: '一次性规则', schedule_rule: undefined, trigger_type: 'run_at', run_at: '2026-11-21T08:00:00+08:00' }),
    ];
    render(<AntApp><AutomationEditView editingId="a1" onExit={() => undefined} /></AntApp>);
    expect(screen.getByPlaceholderText('选择触发时刻')).toBeTruthy();
  });

  it('History tab：loadRuns 拉本规则运行并渲染 status/outcome 胶囊（空 outcome=未回写）', async () => {
    storeState.automations = [auto({})];
    storeState.loadRuns.mockResolvedValue([
      { id: 1, automation_id: 'a1', fire_ts: '', manual: true, status: 'created', session_id: 's1', error: '', created_at: '2026-11-19T10:00:00+08:00', outcome: 'succeeded' },
      { id: 2, automation_id: 'a1', fire_ts: '2026-11-19T09:00:00+08:00', manual: false, status: 'created', session_id: '', error: '', created_at: '2026-11-19T09:00:00+08:00', outcome: '' },
      { id: 3, automation_id: 'a1', fire_ts: '2026-11-18T09:00:00+08:00', manual: false, status: 'failed_enqueue', session_id: '', error: 'boom', created_at: '2026-11-18T09:00:00+08:00', outcome: 'needs_review' },
    ]);
    render(<AntApp><AutomationEditView editingId="a1" onExit={() => undefined} /></AntApp>);
    fireEvent.click(screen.getByText('运行历史'));
    await waitFor(() => expect(storeState.loadRuns).toHaveBeenCalledWith('a1'));
    expect(screen.getByText('手动')).toBeTruthy(); // manual 拍显形
    expect(screen.getByText('成功')).toBeTruthy(); // outcome 胶囊
    expect(screen.getByText('待复核')).toBeTruthy();
    expect(screen.getByText('未回写')).toBeTruthy(); // 空 outcome 如实显形
    expect(screen.getByText('触发失败')).toBeTruthy(); // status 胶囊
    expect(screen.getByText('s1')).toBeTruthy(); // 会话深链列
  });

  it('dirty：未触碰返回直接退出；改标题后返回弹放弃确认', async () => {
    storeState.automations = [auto({})];
    const onExit = vi.fn();
    const { unmount } = render(<AntApp><AutomationEditView editingId="a1" onExit={onExit} /></AntApp>);
    // 未触碰：initial 回填后返回不弹确认
    await waitFor(() => expect(screen.getByDisplayValue('每天巡检')).toBeTruthy());
    fireEvent.click(screen.getByText('返回定时任务'));
    expect(onExit).toHaveBeenCalled();
    unmount();

    const onExit2 = vi.fn();
    render(<AntApp><AutomationEditView editingId="a1" onExit={onExit2} /></AntApp>);
    await waitFor(() => expect(screen.getByDisplayValue('每天巡检')).toBeTruthy());
    fireEvent.change(screen.getByDisplayValue('每天巡检'), { target: { value: '改名后的巡检' } });
    await waitFor(() => expect(screen.getByText('未保存')).toBeTruthy()); // dirty 徽标
    fireEvent.click(screen.getByText('返回定时任务'));
    await waitFor(() => expect(document.querySelectorAll('.ant-modal-confirm').length).toBeGreaterThan(0));
    expect(onExit2).not.toHaveBeenCalled(); // 弹确认拦截，未确认不退出
  });
});

// ── 批616：句式调度条/cron 显形校验/草稿预填/保存并立即运行/分钟档保存死路修复 ──
import * as autoApi from '../../api/automations';
import { useAutomationDraftStore } from '../../store/automationDraftStore';
import { automationDraftKey, clearAutomationDraft, loadAutomationDraft, saveAutomationDraft } from './automationEditDraft';
import { useAutomationEditDirty } from '../../store/automationEditDirtyStore';

describe('AutomationEditView（批616）', () => {
  beforeEach(() => {
    useAutomationDraftStore.setState({ draft: null });
    useAutomationEditDirty.setState({ dirty: false });
  });

  it('建议卡草稿预填：draft store 消费后清空，标题/任务内容/cron 预填且 dirty 置位', () => {
    useAutomationDraftStore.getState().show({
      title: '巡检建议草稿', entry: 'patrol', input: '执行巡检', host: 'node-1', cron_hint: '0 8 * * *',
    });
    render(<AntApp><AutomationEditView editingId={null} onExit={() => undefined} /></AntApp>);
    expect(screen.getByDisplayValue('巡检建议草稿')).toBeTruthy();
    expect(screen.getByDisplayValue('0 8 * * *')).toBeTruthy();
    // 读后即清（防残留污染后续手动新建）
    expect(useAutomationDraftStore.getState().draft).toBeNull();
    // 预填即未保存修改：dirty 置位（返回/切 Tab 走放弃确认）
    expect(useAutomationEditDirty.getState().dirty).toBe(true);
  });

  it('cron 非法表达式显形：预览接口失败=红字提示，不再静默', async () => {
    storeState.automations = [
      auto({ id: 'a1', title: 'cron 规则', schedule_rule: undefined, cron_expr: 'garbage expr' }),
    ];
    vi.mocked(autoApi.previewCron).mockRejectedValueOnce(new Error('bad expr'));
    render(<AntApp><AutomationEditView editingId="a1" onExit={() => undefined} /></AntApp>);
    expect(await screen.findByText(/表达式无法解析/)).toBeTruthy();
  });

  it('builder 分钟档：hour/minute 清零 + anchor_at 注入（旧版保存必 400 的死路修复）', async () => {
    vi.mocked(autoApi.createAutomation).mockResolvedValue({} as never);
    render(<AntApp><AutomationEditView editingId={null} onExit={() => undefined} /></AntApp>);
    fireEvent.change(screen.getByPlaceholderText('如：每天早上9点巡检核心机'), { target: { value: '分钟巡检' } });
    fireEvent.change(screen.getByPlaceholderText('如：执行全量巡检并输出负载、磁盘与安全日志结论'), { target: { value: 'x' } });
    fireEvent.click(screen.getByText('分钟'));
    fireEvent.click(document.querySelector('button[type=submit]') as HTMLElement);
    await waitFor(() => expect(autoApi.createAutomation).toHaveBeenCalled());
    const req = vi.mocked(autoApi.createAutomation).mock.calls[0][0] as { schedule_rule?: { unit: string; hour: number; minute: number; anchor_at: number } };
    expect(req.schedule_rule?.unit).toBe('minute');
    expect(req.schedule_rule?.hour).toBe(0);
    expect(req.schedule_rule?.minute).toBe(0);
    expect((req.schedule_rule?.anchor_at ?? 0) > 0).toBe(true);
  });

  it('编辑态「保存并立即运行」显形；新建态不显形', () => {
    storeState.automations = [auto({})];
    const { unmount } = render(<AntApp><AutomationEditView editingId="a1" onExit={() => undefined} /></AntApp>);
    expect(screen.getByText('保存并立即运行')).toBeTruthy();
    unmount();
    render(<AntApp><AutomationEditView editingId={null} onExit={() => undefined} /></AntApp>);
    expect(screen.queryByText('保存并立即运行')).toBeNull();
  });
});

// 批620：草稿自动恢复——预置 localStorage 草稿，进入编辑页弹「恢复未保存的草稿？」，
// 确认后表单/调度回填（与装载基线比对：有差异才提示）。
describe('AutomationEditView（批620 草稿恢复）', () => {
  it('预置草稿与基线有差异 ⇒ 弹恢复确认 ⇒ 确认后回填', async () => {
    storeState.automations = [auto({ id: 'a1' })];
    saveAutomationDraft(automationDraftKey('a1'), {
      v: 1,
      savedAt: Date.now(),
      form: {
        title: '草稿里的标题', input: '草稿指令', entry: 'patrol', target_kind: 'host',
        host: '', cluster: '', policy_mode: 'confirm', overlap: 'skip', max_runs: 0, team_id: '',
      },
      schedule: { mode: 'cron', cron: '0 8 * * *' },
    });
    render(<AntApp><AutomationEditView editingId="a1" onExit={() => undefined} /></AntApp>);
    const ok = await waitFor(() => {
      const btn = document.querySelector('.ant-modal-confirm .ant-btn-primary') as HTMLElement | null;
      expect(btn).toBeTruthy();
      return btn as HTMLElement;
    });
    fireEvent.click(ok);
    await waitFor(() => expect(screen.getByDisplayValue('草稿里的标题')).toBeTruthy());
    // 调度行回填为 cron 态
    expect(screen.getByDisplayValue('0 8 * * *')).toBeTruthy();
    clearAutomationDraft(automationDraftKey('a1'));
  });

  it('草稿与基线一致 ⇒ 不提示并清掉草稿', async () => {
    storeState.automations = [auto({ id: 'a1' })];
    // 与 auto() fixture 的初始值完全一致（title 每天巡检 / input 执行全量巡检 / builder minute 61）
    saveAutomationDraft(automationDraftKey('a1'), {
      v: 1,
      savedAt: Date.now(),
      form: {
        title: '每天巡检', input: '执行全量巡检', entry: 'patrol', target_kind: 'host',
        host: '', cluster: '', policy_mode: 'confirm', overlap: 'skip', max_runs: 0, team_id: '',
      },
      schedule: { mode: 'builder', unit: 'minute', interval: 61, hour: 0, minute: 0, weekdays: [], month_days: [], months: [] },
    });
    render(<AntApp><AutomationEditView editingId="a1" onExit={() => undefined} /></AntApp>);
    await waitFor(() => expect(screen.getByDisplayValue('每天巡检')).toBeTruthy());
    await new Promise((r) => setTimeout(r, 30));
    expect(document.querySelector('.ant-modal-confirm')).toBeNull();
    expect(loadAutomationDraft(automationDraftKey('a1'))).toBeNull();
  });
});

// 批622：编辑页 ⋯ 管理动作（对标 ZCode 编辑页头部菜单）——暂停走确认、调用 SetEnabled。
describe('AutomationEditView（批622 ⋯ 菜单）', () => {
  it('编辑态 ⋯ → 暂停：确认后调用 setAutomationEnabled(id, false)', async () => {
    storeState.automations = [auto({ id: 'a1', status: 'active' })];
    render(<AntApp><AutomationEditView editingId="a1" onExit={() => undefined} /></AntApp>);
    fireEvent.click(screen.getByLabelText('更多操作'));
    fireEvent.click(await screen.findByText('暂停'));
    const ok = await waitFor(() => {
      const btn = document.querySelector('.ant-modal-confirm .ant-btn-primary') as HTMLElement | null;
      expect(btn).toBeTruthy();
      return btn as HTMLElement;
    });
    fireEvent.click(ok);
    await waitFor(() => expect(autoApi.setAutomationEnabled).toHaveBeenCalledWith('a1', false));
  });

  it('新建态不显示 ⋯ 菜单', () => {
    render(<AntApp><AutomationEditView editingId={null} onExit={() => undefined} /></AntApp>);
    expect(screen.queryByLabelText('更多操作')).toBeNull();
  });
});
