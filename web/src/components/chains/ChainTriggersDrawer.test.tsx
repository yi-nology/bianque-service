// 触发器抽屉（批616）：定时触发的添加/编辑改深链+草稿预填（AutomationFormDrawer 退役后
// 唯一表单面=AutomationEditView）。本测钉住导航契约：添加=showDraft+深链 schedules；
// 编辑=switchWorkflowEdit(id) 写 hash edit 参。
// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { App as AntApp } from 'antd';

vi.mock('../../store/assetNavStore', () => ({
  useAssetNav: (sel: (s: { navigate: () => void; openSession: () => void }) => unknown) =>
    sel({ navigate: vi.fn(), openSession: vi.fn() }),
}));
vi.mock('../../store/authStore', () => ({
  useAuthStore: (sel: (s: { role: string }) => unknown) => sel({ role: 'admin' }),
}));

import { ChainTriggersDrawer } from './ChainTriggersDrawer';
import { useAutomationDraftStore } from '../../store/automationDraftStore';
import { useAutomationEditDirty } from '../../store/automationEditDirtyStore';

const chain = {
  id: 'c1', slug: 'workflow/custom/demo', name: '演示链', description: '', enabled: true,
  spec_yaml: '', team_id: '', created_at: '', updated_at: '', source: '', steps: undefined,
} as never;

beforeEach(() => {
  window.matchMedia = ((q: string) => ({
    matches: false, media: q, onchange: null,
    addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
    dispatchEvent() { return false; },
  })) as unknown as typeof window.matchMedia;
  vi.clearAllMocks();
  useAutomationDraftStore.setState({ draft: null });
  useAutomationEditDirty.setState({ dirty: false });
  window.location.hash = '#/workflows';
});

afterEach(() => {
  cleanup();
  useAutomationDraftStore.setState({ draft: null });
  useAutomationEditDirty.setState({ dirty: false });
  window.location.hash = '';
});

describe('ChainTriggersDrawer（批616）', () => {
  it('添加定时触发：草稿预填（entry=chain+链 slug）+ 深链 schedules', () => {
    render(
      <AntApp>
        <ChainTriggersDrawer chain={chain} triggers={{ schedules: [], alertRoutes: [] }} open onClose={() => undefined} onChanged={() => undefined} />
      </AntApp>,
    );
    fireEvent.click(screen.getByText('添加定时触发'));
    const d = useAutomationDraftStore.getState().draft;
    expect(d?.entry).toBe('chain');
    expect(d?.expert_slug).toBe('workflow/custom/demo');
    expect(d?.title).toBe('演示链 定时触发');
    expect(window.location.hash).toBe('#/workflows?tab=schedules');
  });

  it('编辑定时触发：写 hash edit 参（深链直达编辑页）', () => {
    const trigger = {
      id: 'a1', title: '每 61 分钟', enabled: true, trigger_type: 'cron', cron_expr: '',
      run_at: '', entry: 'chain', host: '', overlap: 'skip', max_runs: 0, run_count: 1,
      status: 'active', next_run_at: '', last_run_at: '', last_session_id: '', created_by: 'u',
      created_at: '', updated_at: '', expert_slug: 'workflow/custom/demo', policy_mode: 'confirm',
      cluster: '', team_id: '', schedule_rule: undefined, last_error: '',
    } as never;
    render(
      <AntApp>
        <ChainTriggersDrawer
          chain={chain}
          triggers={{ schedules: [trigger], alertRoutes: [] }}
          open
          onClose={() => undefined}
          onChanged={() => undefined}
        />
      </AntApp>,
    );
    fireEvent.click(screen.getByText('编辑'));
    expect(window.location.hash).toBe('#/workflows?tab=schedules&edit=a1');
  });
});
