// @vitest-environment jsdom
// 定时任务编辑草稿存取（批620）：round-trip、mode 词表校验、键空间隔离。
import { beforeEach, describe, expect, it } from 'vitest';
import {
  automationDraftKey, clearAutomationDraft, loadAutomationDraft, saveAutomationDraft,
} from './automationEditDraft';

beforeEach(() => {
  clearAutomationDraft(automationDraftKey('a1'));
  clearAutomationDraft(automationDraftKey(null));
});

describe('automationEditDraft', () => {
  it('round-trip：表单 + builder 调度完整保留', () => {
    saveAutomationDraft(automationDraftKey('a1'), {
      v: 1, savedAt: 42,
      form: { title: 'T', input: 'I', entry: 'patrol', target_kind: 'host', max_runs: 3 },
      schedule: { mode: 'builder', unit: 'weekly', interval: 2, hour: 9, minute: 30, weekdays: [1, 5] },
    });
    const d = loadAutomationDraft(automationDraftKey('a1'));
    expect(d?.form.title).toBe('T');
    expect(d?.schedule).toMatchObject({ mode: 'builder', unit: 'weekly', weekdays: [1, 5] });
    expect(d?.savedAt).toBe(42);
  });

  it('mode 词表外/形状破损拒载', () => {
    localStorage.setItem(automationDraftKey('a1'), JSON.stringify({ v: 1, form: {}, schedule: { mode: 'weird' } }));
    expect(loadAutomationDraft(automationDraftKey('a1'))).toBeNull();
    localStorage.setItem(automationDraftKey('a1'), JSON.stringify({ v: 2, form: {}, schedule: { mode: 'cron' } }));
    expect(loadAutomationDraft(automationDraftKey('a1'))).toBeNull();
  });

  it('键空间：新建与编辑隔离，清除只清目标', () => {
    saveAutomationDraft(automationDraftKey(null), { v: 1, savedAt: 1, form: { title: 'new' }, schedule: { mode: 'once', run_at: '' } });
    saveAutomationDraft(automationDraftKey('a1'), { v: 1, savedAt: 2, form: { title: 'edit' }, schedule: { mode: 'cron', cron: '0 9 * * *' } });
    expect(loadAutomationDraft(automationDraftKey('a1'))?.form.title).toBe('edit');
    clearAutomationDraft(automationDraftKey('a1'));
    expect(loadAutomationDraft(automationDraftKey('a1'))).toBeNull();
    expect(loadAutomationDraft(automationDraftKey(null))?.form.title).toBe('new');
  });
});
